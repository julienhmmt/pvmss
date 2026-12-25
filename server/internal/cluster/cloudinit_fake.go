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

	config := CloudInitConfig{
		User: login.User, Password: login.Password, SSHKeys: login.SSHKeys, IPMode: CloudInitIPModeDHCP,
		Agent: true, PasswordSet: login.Password != "", LoginEditable: true,
	}

	if state.cloudInitConfigs == nil {
		state.cloudInitConfigs = make(map[fakeCloudInitKey]CloudInitConfig)
	}

	state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}] = cloneCloudInitConfig(config)
	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_cloudinit_login", CloudInitData: config})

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
