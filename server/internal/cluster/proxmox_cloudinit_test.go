package cluster

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const (
	ipconfig0 = "ipconfig0"
	ipDHCP    = "ip=dhcp"
)
const optionSSHKeys = "sshkeys"

func TestParseCloudInitConfig(t *testing.T) {
	t.Parallel()

	cfg := proxmoxVMConfig{
		"ciuser":       fixtureCloudInitUser,
		optionSSHKeys:  url.QueryEscape("ssh-ed25519 AAAA demo@laptop\nssh-ed25519 BBBB demo2@laptop"),
		ipconfig0:      "ip=10.0.0.42/24,gw=10.0.0.1",
		"nameserver":   fixtureCloudInitDNS,
		"searchdomain": "example.internal",
	}

	got := parseCloudInitConfig(cfg)

	if got.User != fixtureCloudInitUser || got.Password != "" {
		t.Errorf("user/password = %q/%q", got.User, got.Password)
	}

	if len(got.SSHKeys) != 2 {
		t.Fatalf("sshkeys = %v", got.SSHKeys)
	}

	if got.IPMode != CloudInitIPModeStatic || got.IPAddress != "10.0.0.42/24" || got.Gateway != fixtureCloudInitDNS {
		t.Errorf("ip = %+v", got)
	}

	if got.DNSServer != fixtureCloudInitDNS || got.SearchDomain != "example.internal" {
		t.Errorf("dns/search = %q/%q", got.DNSServer, got.SearchDomain)
	}
}

func TestParseCloudInitConfig_DHCPDefault(t *testing.T) {
	t.Parallel()

	got := parseCloudInitConfig(proxmoxVMConfig{})
	if got.IPMode != CloudInitIPModeDHCP {
		t.Errorf("IPMode = %q, want dhcp default", got.IPMode)
	}
}

func TestProxmox_GetCloudInitConfig(t *testing.T) {
	t.Parallel()

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":{"ciuser":"debian","ipconfig0":"ip=dhcp"}}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}

	got, err := p.GetCloudInitConfig(context.Background(), testNodeName, testVMID)
	if err != nil {
		t.Fatalf("GetCloudInitConfig: %v", err)
	}

	if got.User != fixtureCloudInitUser || got.IPMode != CloudInitIPModeDHCP {
		t.Errorf("got = %+v", got)
	}
}

// TestAgentEnabled verifies the agent= grammar: the first comma token decides,
// so "0,frozen=1" is disabled and "1,frozen=1" enabled.
func TestAgentEnabled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "empty is disabled", raw: "", want: false},
		{name: "0 is disabled", raw: "0", want: false},
		{name: "1 is enabled", raw: "1", want: true},
		{name: "1 with frozen is enabled", raw: "1,frozen=1", want: true},
		{name: "0 with frozen is disabled", raw: "0,frozen=1", want: false},
		{name: "enabled=1 key form is enabled", raw: "enabled=1", want: true},
		{name: "enabled=1 with type is enabled", raw: "enabled=1,type=virtio", want: true},
		{name: "enabled=0 key form is disabled", raw: "enabled=0", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := agentEnabled(tc.raw); got != tc.want {
				t.Errorf("agentEnabled(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestHasCloudInitDrive(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		key, value string
		want       bool
	}{
		"documented slot":  {cdromDiskKey, "local-lvm:vm-9000-cloudinit,media=cdrom,size=4M", true},
		"pvmss slot":       {"ide3", "local-lvm:cloudinit", true},
		"scsi slot":        {"scsi2", "local-lvm:vm-9000-cloudinit,media=cdrom", true},
		"file storage":     {"sata0", "local:9000/vm-9000-cloudinit.qcow2,media=cdrom", true},
		"iso":              {cdromDiskKey, "local:iso/cloudinit-tools.iso,media=cdrom", false},
		"data disk":        {diskKeySCSI0, "local-lvm:vm-9000-disk-0,size=8G", false},
		"empty cdrom":      {cdromDiskKey, "none,media=cdrom", false},
		"storage named so": {diskKeySCSI0, "cloudinit:vm-9000-disk-0,size=8G", false},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := hasCloudInitDrive(proxmoxVMConfig{tt.key: tt.value}); got != tt.want {
				t.Errorf("hasCloudInitDrive(%s=%s) = %v, want %v", tt.key, tt.value, got, tt.want)
			}
		})
	}
}

func TestParseDisks_SkipsCloudInitDriveOnAnyBus(t *testing.T) {
	t.Parallel()

	cfg := proxmoxVMConfig{
		diskKeySCSI0: "local-lvm:vm-9000-disk-0,size=8G",
		"scsi2":      "local-lvm:vm-9000-cloudinit,media=cdrom,size=4M",
	}

	if disks, _ := parseDisks(cfg); len(disks) != 1 || disks[0].Key != diskKeySCSI0 {
		t.Errorf("parseDisks = %+v, want scsi0 only", disks)
	}
}

// setLogin runs SetCloudInitLogin against a VM with the given config and
// returns the form Proxmox received (nil when nothing was written).
func setLogin(t *testing.T, config string, login CloudInitLogin) (url.Values, error) {
	t.Helper()

	return writeLogin(t, config, login, Proxmox.SetCloudInitLogin)
}

func writeLogin(t *testing.T, config string, login CloudInitLogin, write func(Proxmox, context.Context, string, int, CloudInitLogin) error) (url.Values, error) {
	t.Helper()

	var form url.Values

	srv := newProxmoxTestServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONFixture(t, w, `{"data":`+config+`}`)
		})
		mux.HandleFunc("PUT /api2/json/nodes/node01/qemu/101/config", func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}

			form = r.PostForm

			writeJSONFixture(t, w, `{"data":null}`)
		})
	})

	p := Proxmox{BaseURL: srv.URL, APITokenName: testTokenName, APITokenValue: testTokenVal}
	err := write(p, context.Background(), testNodeName, testVMID, login)

	return form, err
}

func TestProxmox_SetCloudInitLogin(t *testing.T) {
	t.Parallel()

	keys := []string{"ssh-ed25519 AA+A/B= alice@laptop", "ssh-rsa CCCC"}
	login := CloudInitLogin{User: fixtureCloudInitUser, Password: "p@ss w+rd", SSHKeys: keys}

	form, err := setLogin(t, `{
		"ide2":"local-lvm:vm-101-cloudinit,media=cdrom",
		"net0":"virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0",
		"net1":"virtio=AA:BB:CC:DD:EE:02,bridge=vmbr1",
		"ipconfig1":"ip=10.0.0.2/24"
	}`, login)
	if err != nil {
		t.Fatalf("SetCloudInitLogin: %v", err)
	}

	encoded := form.Get(optionSSHKeys)
	form.Del(optionSSHKeys)

	want := url.Values{"ciuser": {fixtureCloudInitUser}, "cipassword": {"p@ss w+rd"}, ipconfig0: {ipDHCP}, "ciupgrade": {"0"}}
	if !reflect.DeepEqual(form, want) {
		t.Errorf("form = %v, want %v", form, want)
	}

	if strings.ContainsAny(encoded, "+@ ") {
		t.Errorf("sshkeys = %q, want every reserved character percent-encoded", encoded)
	}

	if got := parseCloudInitConfig(proxmoxVMConfig{optionSSHKeys: encoded}).SSHKeys; !reflect.DeepEqual(got, keys) {
		t.Errorf("round-tripped keys = %q, want %q", got, keys)
	}
}

func TestProxmox_SetCloudInitLogin_KeepsTemplateUpgradeChoice(t *testing.T) {
	t.Parallel()

	form, err := setLogin(t, `{"ide2":"local-lvm:vm-101-cloudinit","ciupgrade":1}`, CloudInitLogin{User: fixtureCloudInitUser, Password: "password"})
	if err != nil {
		t.Fatalf("SetCloudInitLogin: %v", err)
	}

	if form.Has("ciupgrade") || form.Has(optionSSHKeys) {
		t.Errorf("form = %v, want neither ciupgrade nor sshkeys", form)
	}
}

func TestProxmox_SetCloudInitLogin_NoDrive(t *testing.T) {
	t.Parallel()

	form, err := setLogin(t, `{"ide2":"none,media=cdrom"}`, CloudInitLogin{User: fixtureCloudInitUser})
	if !errors.Is(err, ErrNoCloudInitDrive) || form != nil {
		t.Errorf("err = %v, form = %v, want ErrNoCloudInitDrive and no write", err, form)
	}
}

func TestProxmox_UpdateCloudInitLogin(t *testing.T) {
	t.Parallel()

	const drive = `"ide2":"local-lvm:vm-101-cloudinit","net0":"virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0"`

	for name, testCase := range map[string]struct {
		config string
		want   url.Values
		err    error
	}{
		"clears removed keys, keeps the network": {
			config: `{` + drive + `,"sshkeys":"ssh-rsa%20AAAA","ciupgrade":0}`,
			want:   url.Values{"delete": {optionSSHKeys}},
		},
		"no key to clear":        {config: `{` + drive + `,"ciupgrade":0}`, want: url.Values{}},
		"windows":                {config: `{` + drive + `,"ostype":"win11"}`, err: ErrNoCloudInitDrive},
		"custom user-data":       {config: `{` + drive + `,"cicustom":"meta=local:snippets/m.yml,user=local:snippets/u.yml"}`, err: ErrNoCloudInitDrive},
		"custom vendor-data set": {config: `{` + drive + `,"cicustom":"vendor=local:snippets/v.yml","ciupgrade":0}`, want: url.Values{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			form, err := writeLogin(t, testCase.config, CloudInitLogin{User: fixtureCloudInitUser}, Proxmox.UpdateCloudInitLogin)
			if err == nil && form.Get("ciuser") != fixtureCloudInitUser {
				t.Errorf("ciuser = %q", form.Get("ciuser"))
			}

			form.Del("ciuser")

			if !errors.Is(err, testCase.err) || !reflect.DeepEqual(form, testCase.want) {
				t.Errorf("form = %v, err = %v, want %v, %v", form, err, testCase.want, testCase.err)
			}
		})
	}
}

func TestProxmox_SetCloudInitAddress(t *testing.T) {
	t.Parallel()

	const nics = `"ide2":"local-lvm:vm-101-cloudinit","net0":"virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0","net1":"virtio=AA:BB:CC:DD:EE:02,bridge=vmbr1"`

	fixed := CloudInitAddress{CIDR: "10.0.0.10/24", Gateway: "10.0.0.1", DNS: "10.0.0.2 10.0.0.3"}

	for name, testCase := range map[string]struct {
		config  string
		address CloudInitAddress
		want    url.Values
		err     error
	}{
		"fixed address, the other card on DHCP": {
			config:  `{` + nics + `,"ipconfig0":"ip=10.0.0.99/24,ip6=auto","ipconfig1":"ip=192.0.2.9/24,ip6=2001:db8::9/64"}`,
			address: fixed,
			want:    url.Values{ipconfig0: {"ip=10.0.0.10/24,gw=10.0.0.1,ip6=auto"}, "ipconfig1": {ipDHCP}, "nameserver": {"10.0.0.2 10.0.0.3"}},
		},
		"DHCP drops the inherited address": {
			config: `{` + nics + `,"ipconfig0":"ip=10.0.0.99/24,gw=10.0.0.1"}`,
			want:   url.Values{ipconfig0: {ipDHCP}, "ipconfig1": {ipDHCP}},
		},
		"no drive":          {config: `{"net0":"virtio,bridge=vmbr0"}`, address: fixed, err: ErrNoCloudInitDrive},
		"custom network":    {config: `{` + nics + `,"cicustom":"network=local:snippets/n.yml"}`, address: fixed, err: ErrNoCloudInitDrive},
		"card is not there": {config: `{` + nics + `}`, address: CloudInitAddress{NIC: 4, CIDR: "10.0.0.10/24"}, err: ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			form, err := writeLogin(t, testCase.config, CloudInitLogin{}, func(p Proxmox, ctx context.Context, node string, vmid int, _ CloudInitLogin) error {
				return p.SetCloudInitAddress(ctx, node, vmid, testCase.address)
			})
			if !errors.Is(err, testCase.err) || !reflect.DeepEqual(form, testCase.want) {
				t.Errorf("form = %v, err = %v, want %v, %v", form, err, testCase.want, testCase.err)
			}
		})
	}
}

func TestParseNetworkInterfaces_StaticIP(t *testing.T) {
	t.Parallel()

	cfg := proxmoxVMConfig{
		"net0": "virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0", ipconfig0: "ip=10.0.0.42/24,gw=10.0.0.1",
		"net1": "virtio=AA:BB:CC:DD:EE:02,bridge=vmbr0", "ipconfig1": ipDHCP,
	}

	// Without a drive the option never reaches the guest.
	if nics := parseNetworkInterfaces(cfg); nics[0].StaticIP != "" {
		t.Errorf("StaticIP without a drive = %q, want none", nics[0].StaticIP)
	}

	cfg["ide2"] = "local-lvm:vm-101-cloudinit"

	if nics := parseNetworkInterfaces(cfg); nics[0].StaticIP != "10.0.0.42/24" || nics[1].StaticIP != "" {
		t.Errorf("static addresses = %q, %q", nics[0].StaticIP, nics[1].StaticIP)
	}
}

// The template's shared secrets must not open the account the user asked for.
func TestProxmox_SetCloudInitLogin_DropsTemplateSecrets(t *testing.T) {
	t.Parallel()

	const template = `{"ide2":"local-lvm:vm-101-cloudinit","ciupgrade":0,"cipassword":"**********","sshkeys":"ssh-rsa%20AAAA"}`

	for want, login := range map[string]CloudInitLogin{
		optionSSHKeys: {User: fixtureCloudInitUser, Password: "password"},
		"cipassword":  {User: fixtureCloudInitUser, SSHKeys: []string{"ssh-rsa BBBB"}},
		"":            {User: fixtureCloudInitUser, Password: "password", SSHKeys: []string{"ssh-rsa BBBB"}},
	} {
		form, err := setLogin(t, template, login)
		if err != nil || form.Get("delete") != want {
			t.Errorf("delete = %q, %v, want %q", form.Get("delete"), err, want)
		}
	}
}

func TestProxmox_SetCloudInitLogin_CustomUserData(t *testing.T) {
	t.Parallel()

	form, err := setLogin(t, `{"ide2":"local-lvm:vm-101-cloudinit","cicustom":"user=local:snippets/u.yml"}`, CloudInitLogin{User: fixtureCloudInitUser})
	if !errors.Is(err, ErrNoCloudInitDrive) || form != nil {
		t.Errorf("err = %v, form = %v, want ErrNoCloudInitDrive and no write", err, form)
	}
}
