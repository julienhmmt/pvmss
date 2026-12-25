package cluster

import "context"

const (
	// A syntactically valid key: the form sends existing keys back on save, and
	// the server rejects anything ssh.ParseAuthorizedKey cannot read.
	fakeSSHKey       = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g alice@laptop"
	fakeSearchDomain = "example.internal"
)

// originalFakeCloudInitConfigs returns the initial structured state used by the fake browser demo.
// Agent is true: the demo VMs mirror what the real create path provisions (agent=1).
func originalFakeCloudInitConfigs() map[fakeCloudInitKey]CloudInitConfig {
	return map[fakeCloudInitKey]CloudInitConfig{
		{node: FakeNode01, vmid: 100}: {
			User:         FakeCloudInitUser,
			SSHKeys:      []string{fakeSSHKey},
			IPMode:       CloudInitIPModeDHCP,
			DNSServer:    FakeCloudInitDNS,
			SearchDomain: fakeSearchDomain,
			Agent:        true,
			// Only VMs built from a cloud-init template have a drive.
			LoginEditable: true,
		},
		{node: FakeNode01, vmid: 101}: {
			User:         FakeCloudInitUser,
			SSHKeys:      []string{fakeSSHKey},
			IPMode:       CloudInitIPModeStatic,
			IPAddress:    "10.0.0.42/24",
			Gateway:      FakeCloudInitDNS,
			DNSServer:    FakeCloudInitDNS,
			SearchDomain: fakeSearchDomain,
			Agent:        true,
			// Only VMs built from a cloud-init template have a drive.
			LoginEditable: true,
		},
		{node: FakeNode01, vmid: 102}: {
			User:         FakeCloudInitUser,
			SSHKeys:      []string{fakeSSHKey},
			IPMode:       CloudInitIPModeDHCP,
			DNSServer:    FakeCloudInitDNS,
			SearchDomain: fakeSearchDomain,
			Agent:        true,
			// Only VMs built from a cloud-init template have a drive.
			LoginEditable: true,
		},
	}
}

func cloneCloudInitConfig(config CloudInitConfig) CloudInitConfig {
	config.SSHKeys = append([]string(nil), config.SSHKeys...)
	config.Password = ""

	return config
}

// SetCloudInitLogin mirrors Proxmox.SetCloudInitLogin on the fake state.
func (fake Fake) SetCloudInitLogin(_ context.Context, node string, vmid int, login CloudInitLogin) error {
	state := fake.stateOrDefault()

	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	if state.findVM(node, vmid) < 0 {
		return ErrNotFound
	}

	config := state.newCloudInitConfig(node, vmid)
	config.User, config.Password, config.SSHKeys = login.User, login.Password, login.SSHKeys
	config.PasswordSet = login.Password != ""

	state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}] = cloneCloudInitConfig(config)
	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_cloudinit_login", CloudInitData: config})

	return nil
}

// newCloudInitConfig returns the options already set on a clone, or a clone's
// defaults. The caller holds vmMu.
func (state *fakeState) newCloudInitConfig(node string, vmid int) CloudInitConfig {
	if state.cloudInitConfigs == nil {
		state.cloudInitConfigs = make(map[fakeCloudInitKey]CloudInitConfig)
	}

	if config, ok := state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}]; ok {
		return config
	}

	return CloudInitConfig{IPMode: CloudInitIPModeDHCP, Agent: true, LoginEditable: true}
}

// SetCloudInitAddress mirrors Proxmox.SetCloudInitAddress on the fake state.
func (fake Fake) SetCloudInitAddress(_ context.Context, node string, vmid int, address CloudInitAddress) error {
	state := fake.stateOrDefault()

	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	index := state.findVM(node, vmid)
	if index < 0 {
		return ErrNotFound
	}

	config := state.newCloudInitConfig(node, vmid)
	config.IPMode, config.IPAddress, config.Gateway = CloudInitIPModeDHCP, address.CIDR, address.Gateway

	if address.CIDR != "" {
		config.IPMode = CloudInitIPModeStatic
	}

	if address.DNS != "" {
		config.DNSServer = address.DNS
	}

	state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}] = config

	nics := state.vms[index].NetworkInterfaces
	for i := range nics {
		nics[i].StaticIP = ""
		if nics[i].Index == address.NIC {
			nics[i].StaticIP = address.CIDR
		}
	}

	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_cloudinit_address", CloudInitData: config})

	return nil
}

// UpdateCloudInitLogin mirrors Proxmox.UpdateCloudInitLogin on the fake state.
func (fake Fake) UpdateCloudInitLogin(_ context.Context, node string, vmid int, login CloudInitLogin) error {
	state := fake.stateOrDefault()

	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	if state.findVM(node, vmid) < 0 {
		return ErrNotFound
	}

	key := fakeCloudInitKey{node: node, vmid: vmid}

	config, ok := state.cloudInitConfigs[key]
	if !ok || !config.LoginEditable {
		return ErrNoCloudInitDrive
	}

	config.User, config.SSHKeys = login.User, login.SSHKeys
	config.PasswordSet = config.PasswordSet || login.Password != ""
	state.cloudInitConfigs[key] = cloneCloudInitConfig(config)

	config.Password = login.Password
	state.record(FakeCall{Node: node, VMID: vmid, Action: "update_cloudinit_login", CloudInitData: config})

	return nil
}
