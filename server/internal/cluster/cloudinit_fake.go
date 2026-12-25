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
		},
		{node: FakeNode01, vmid: 102}: {
			User:         FakeCloudInitUser,
			SSHKeys:      []string{fakeSSHKey},
			IPMode:       CloudInitIPModeDHCP,
			DNSServer:    FakeCloudInitDNS,
			SearchDomain: fakeSearchDomain,
			Agent:        true,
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

	config := CloudInitConfig{User: login.User, Password: login.Password, SSHKeys: login.SSHKeys, IPMode: CloudInitIPModeDHCP}

	if state.cloudInitConfigs == nil {
		state.cloudInitConfigs = make(map[fakeCloudInitKey]CloudInitConfig)
	}

	state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}] = cloneCloudInitConfig(config)
	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_cloudinit_login", CloudInitData: config})

	return nil
}
