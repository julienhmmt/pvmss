package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// ErrNoCloudInitDrive reports a VM without a usable cloud-init drive (see
// loginEditable). Proxmox accepts the cloud-init options there but never hands
// them to the guest.
var ErrNoCloudInitDrive = errors.New("vm has no usable cloud-init drive")

// cloudInitVolumeRe matches a cloud-init drive's volume, as qemu-server's
// drive_is_cloudinit does.
var cloudInitVolumeRe = regexp.MustCompile(`[:/](?:vm-\d+-)?cloudinit(?:\.\w+)?$`)

func isCloudInitVolume(value string) bool {
	volume, _, _ := strings.Cut(value, ",")

	return cloudInitVolumeRe.MatchString(volume)
}

// hasCloudInitDrive looks at every slot: the Proxmox documentation uses ide2,
// its web UI offers any IDE, SATA or SCSI slot.
func hasCloudInitDrive(cfg proxmoxVMConfig) bool {
	for bus, last := range proxmoxBusRange {
		for index := range last + 1 {
			if isCloudInitVolume(cfg.str(fmt.Sprintf("%s%d", bus, index))) {
				return true
			}
		}
	}

	return false
}

// GetCloudInitConfig implements CloudInitReader by reading the live VM
// config. Password is always left empty: Proxmox does not return cipassword
// on read (write-only), matching the fake's own cloneCloudInitConfig, which
// clears it too.
func (p Proxmox) GetCloudInitConfig(ctx context.Context, node string, vmid int) (CloudInitConfig, error) {
	cfg, err := fetchVMConfig(ctx, p.rest(), node, vmid)
	if err != nil {
		return CloudInitConfig{}, err
	}

	return parseCloudInitConfig(cfg), nil
}

// encodeSSHKeys percent-encodes a newline-joined key list for Proxmox's
// sshkeys form field. Proxmox's own format validator rejects the result of
// url.PathEscape: RFC3986 leaves path-segment sub-delims - notably '@',
// which every "user@host" SSH key comment contains - unescaped, and Proxmox
// requires those escaped too ("sshkeys: invalid format - invalid urlencoded
// string", confirmed live). url.QueryEscape escapes those, matching what
// ProxMate's encodeURIComponent produces, but it also turns space into '+'
// - and Proxmox decodes with Perl's uri_unescape, which does NOT turn '+'
// back into a space, corrupting the key. Escaping first and then rewriting
// only the '+' that QueryEscape used for space back to '%20' gets both
// right: QueryEscape already turned any literal '+' in the input into
// "%2B", so every remaining '+' in its output is unambiguously an encoded
// space. The read side (parseCloudInitConfig) stays PathUnescape - a
// general percent-decoder that handles %40, %20, %2B and everything else
// this produces identically.
func encodeSSHKeys(keys []string) string {
	return strings.ReplaceAll(url.QueryEscape(strings.Join(keys, "\n")), "+", "%20")
}

// SetCloudInitLogin writes the account through the VM's native cloud-init
// options. It must run before the first start. Two defaults come with it:
//   - DHCP on every NIC without an address, because Proxmox leaves a NIC
//     without ipconfigN out of the generated network configuration;
//   - no package upgrade on first boot, which can only time out on a
//     disconnected network.
//
// A value already set on the template wins over both. The template's password
// and SSH keys do not: left in place, they would open the user's own account to
// everyone who knows them.
func (p Proxmox) SetCloudInitLogin(ctx context.Context, node string, vmid int, login CloudInitLogin) error {
	return p.writeCloudInitLogin(ctx, node, vmid, login, func(cfg proxmoxVMConfig, form url.Values) {
		if inherited := inheritedSecrets(cfg, login); len(inherited) > 0 {
			form.Set("delete", strings.Join(inherited, ","))
		}

		for index := range NetworkSlots {
			key := fmt.Sprintf("ipconfig%d", index)
			if cfg.str(fmt.Sprintf("net%d", index)) != "" && cfg.str(key) == "" {
				form.Set(key, "ip=dhcp")
			}
		}
	})
}

// UpdateCloudInitLogin implements CloudInitWriter. The new account reaches the
// guest when Proxmox next starts the VM. It leaves the network options alone:
// an installed guest may have been configured by hand.
func (p Proxmox) UpdateCloudInitLogin(ctx context.Context, node string, vmid int, login CloudInitLogin) error {
	return p.writeCloudInitLogin(ctx, node, vmid, login, func(cfg proxmoxVMConfig, form url.Values) {
		if len(login.SSHKeys) == 0 && cfg.str("sshkeys") != "" {
			form.Set("delete", "sshkeys")
		}
	})
}

// writeCloudInitLogin writes the account options, plus those extend adds from
// the live config.
func (p Proxmox) writeCloudInitLogin(ctx context.Context, node string, vmid int, login CloudInitLogin, extend func(proxmoxVMConfig, url.Values)) error {
	rest := p.rest()

	cfg, err := fetchVMConfig(ctx, rest, node, vmid)
	if err != nil {
		return err
	}

	if !loginEditable(cfg) {
		return ErrNoCloudInitDrive
	}

	form := url.Values{"ciuser": {login.User}}

	if login.Password != "" {
		form.Set("cipassword", login.Password)
	}

	if len(login.SSHKeys) > 0 {
		form.Set("sshkeys", encodeSSHKeys(login.SSHKeys))
	}

	if _, set := cfg["ciupgrade"]; !set {
		form.Set("ciupgrade", "0")
	}

	extend(cfg, form)

	_, err = rest.do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// loginEditable reports whether the native login options reach the guest: it
// needs a cloud-init drive, no custom user-data that replaces them, and a Linux
// guest (Proxmox stores a Windows password unhashed).
func loginEditable(cfg proxmoxVMConfig) bool {
	return hasCloudInitDrive(cfg) && !hasCustomSnippet(cfg, "user") && !strings.HasPrefix(cfg.str("ostype"), "w")
}

// inheritedSecrets lists the template's login secrets that login does not replace.
func inheritedSecrets(cfg proxmoxVMConfig, login CloudInitLogin) []string {
	var keys []string

	if login.Password == "" && cfg.str("cipassword") != "" {
		keys = append(keys, "cipassword")
	}

	if len(login.SSHKeys) == 0 && cfg.str("sshkeys") != "" {
		keys = append(keys, "sshkeys")
	}

	return keys
}

// hasCustomSnippet reports whether a cicustom file replaces what Proxmox
// generates for part ("user", "network").
func hasCustomSnippet(cfg proxmoxVMConfig, part string) bool {
	for option := range strings.SplitSeq(cfg.str("cicustom"), ",") {
		if strings.HasPrefix(option, part+"=") {
			return true
		}
	}

	return false
}

// addressEditable reports whether the native address options reach the guest.
func addressEditable(cfg proxmoxVMConfig) bool {
	return hasCloudInitDrive(cfg) && !hasCustomSnippet(cfg, "network")
}

// SetCloudInitAddress configures a new clone's network cards: the one named by
// address gets it, and the others use DHCP. A fixed address inherited from the
// source is never kept, because two VMs would then share it.
func (p Proxmox) SetCloudInitAddress(ctx context.Context, node string, vmid int, address CloudInitAddress) error {
	rest := p.rest()

	cfg, err := fetchVMConfig(ctx, rest, node, vmid)
	if err != nil {
		return err
	}

	if !addressEditable(cfg) {
		return ErrNoCloudInitDrive
	}

	if cfg.str(fmt.Sprintf("net%d", address.NIC)) == "" {
		return fmt.Errorf("%w: network card %d", ErrNotFound, address.NIC)
	}

	form := url.Values{}

	for index := range NetworkSlots {
		if cfg.str(fmt.Sprintf("net%d", index)) == "" {
			continue
		}

		ipv4 := "ip=dhcp"
		if index == address.NIC && address.CIDR != "" {
			ipv4 = "ip=" + address.CIDR
			if address.Gateway != "" {
				ipv4 += ",gw=" + address.Gateway
			}
		}

		key := fmt.Sprintf("ipconfig%d", index)
		form.Set(key, ipv4+automaticIPv6(cfg.str(key)))
	}

	if address.DNS != "" {
		form.Set("nameserver", address.DNS)
	}

	_, err = rest.do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// automaticIPv6 returns the ip6= option of an ipconfigN value when it is
// automatic. A fixed IPv6 address belongs to the source VM.
func automaticIPv6(raw string) string {
	for option := range strings.SplitSeq(raw, ",") {
		if option == "ip6=auto" || option == "ip6=dhcp" {
			return "," + option
		}
	}

	return ""
}

// staticIPv4 returns the fixed address of an ipconfigN value, if any.
func staticIPv4(raw string) string {
	var config CloudInitConfig

	parseIPConfig(raw, &config)

	return config.IPAddress
}

func parseCloudInitConfig(cfg proxmoxVMConfig) CloudInitConfig {
	result := CloudInitConfig{
		IPMode: CloudInitIPModeDHCP, User: cfg.str("ciuser"), Agent: agentEnabled(cfg.str("agent")),
		PasswordSet: cfg.str("cipassword") != "", LoginEditable: loginEditable(cfg),
	}

	if keys := cfg.str("sshkeys"); keys != "" {
		// encodeSSHKeys never emits a literal '+' (every space and literal
		// '+' in the input is percent-encoded), so a plain %XX decoder is
		// the exact inverse - matching Proxmox's own uri_unescape on the
		// read side too, which likewise never turns '+' into a space.
		decoded, err := url.PathUnescape(keys)
		if err != nil {
			decoded = keys
		}

		for key := range strings.SplitSeq(decoded, "\n") {
			if key = strings.TrimSpace(key); key != "" {
				result.SSHKeys = append(result.SSHKeys, key)
			}
		}
	}

	if ipconfig := cfg.str("ipconfig0"); ipconfig != "" {
		parseIPConfig(ipconfig, &result)
	}

	result.DNSServer = cfg.str("nameserver")
	result.SearchDomain = cfg.str("searchdomain")

	return result
}

// agentEnabled parses the VM config's agent= flag. Proxmox's grammar is
// "[1|0][,frozen=[1|0]]" - the first comma token decides, so "0,frozen=1" is
// disabled and "1,frozen=1" is enabled.
func agentEnabled(raw string) bool {
	first, _, _ := strings.Cut(raw, ",")

	// Proxmox accepts both "1,..." and the keyed "enabled=1,..." form.
	return strings.TrimPrefix(first, "enabled=") == "1"
}

// parseIPConfig reads Proxmox's ipconfigN grammar ("ip=dhcp" or
// "ip=<addr>/<cidr>,gw=<gateway>") into result.
func parseIPConfig(raw string, result *CloudInitConfig) {
	for opt := range strings.SplitSeq(raw, ",") {
		key, val, ok := strings.Cut(opt, "=")
		if !ok {
			continue
		}

		switch key {
		case "ip":
			if val == "dhcp" {
				result.IPMode = CloudInitIPModeDHCP
			} else {
				result.IPMode = CloudInitIPModeStatic
				result.IPAddress = val
			}
		case "gw":
			result.Gateway = val
		}
	}
}
