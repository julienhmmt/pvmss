//nolint:wsl_v5 // fake state methods keep mutation and call recording adjacent
package cluster

import (
	"context"
	"io"
	"slices"
	"time"
)

const (
	actionStart    = "start"
	actionStop     = "stop"
	actionShutdown = "shutdown"
	actionReboot   = "reboot"
	actionReset    = "reset"
	actionPause    = "pause"
	actionResume   = "resume"
)

// Fake is the built-in cluster substitute, serving a stable in-memory dataset.
// Writes mutate the dataset under a mutex and are recorded for assertions.
// Prefer NewFake for isolated state; tests that mutate the shared zero-value Fake must defer ResetFake.
type Fake struct {
	TOTPCode    string // Optional second factor for isolated test clusters.
	ClusterName string
	state       *fakeState
}

// FakeCall is one recorded write against the fake cluster.
type FakeCall struct {
	Node          string
	VMID          int
	Action        string
	Name          string
	Pool          string
	Full          bool
	Online        bool
	DiskKey       string
	Bus           string
	Storage       string
	Filename      string
	Content       string
	SizeGB        int
	Sockets       int
	Cores         int
	MemoryMB      int
	BootOrder     []string
	CloudInitData CloudInitConfig
}

// RoleCall records an actual shared-role creation in the fake cluster.
type RoleCall struct {
	Privileges []string
	At         time.Time
}

// ACLEntry records a pool ACL binding in the fake cluster.
type ACLEntry struct {
	Username string
	PoolID   string
	Role     string
}

type fakeCloudInitKey struct {
	node string
	vmid int
}

// Snapshot returns a defensive copy of the fake dataset after applying prior writes.
func (fake Fake) Snapshot(_ context.Context) (Snapshot, error) {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return Snapshot{}, ErrUnreachable
	}
	state.vmMu.RLock()
	defer state.vmMu.RUnlock()
	nodes, sourceVMs, storages, version := fake.snapshotSources()
	nodesCopy := slices.Clone(nodes)
	vms := slices.Clone(sourceVMs)
	for i, vm := range sourceVMs {
		vms[i].Cluster = fake.ClusterName
		vms[i].Tags = append([]string(nil), vm.Tags...)
		vms[i].BootOrder = append([]string(nil), vm.BootOrder...)
		vms[i].Disks = append([]Disk(nil), vm.Disks...)
		vms[i].NetworkInterfaces = CloneNetworkInterfaces(vm.NetworkInterfaces)
		vms[i].CPUUsage, vms[i].MemoryUsed = fakeUsage(vm)
		for diskIndex := range vms[i].Disks {
			vms[i].Disks[diskIndex].IsBoot = false
		}
	}
	return Snapshot{Nodes: nodesCopy, VMs: vms, Storages: slices.Clone(storages), ProxmoxVersion: version}, nil
}

// DisplayName returns the fake cluster's deterministic logical name.
func (fake Fake) DisplayName(_ context.Context) (string, error) {
	if fake.unavailable() {
		return "", ErrUnreachable
	}
	if fake.ClusterName == "" {
		return "fake-cluster", nil
	}
	return fake.ClusterName, nil
}

// Authenticate implements Client using demonstration-only PVE identities.
func (fake Fake) Authenticate(_ context.Context, username, password string) (Identity, error) {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return Identity{}, ErrUnreachable
	}
	state.identMu.RLock()
	defer state.identMu.RUnlock()

	identity, ok := state.identities[username]
	if !ok || password == "" || password != identity.password {
		return Identity{}, ErrNotFound
	}

	if fake.totpCodeFor(state, username) != "" {
		return Identity{}, &TOTPChallengeError{Username: username}
	}
	return Identity{Username: username, Pool: identity.pool, IsAdmin: identity.isAdmin}, nil
}

// ChangePassword updates the fake in-memory identity table after checking the old password.
func (fake Fake) ChangePassword(_ context.Context, username, oldPassword, newPassword string) error {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return ErrUnreachable
	}
	state.identMu.Lock()
	defer state.identMu.Unlock()

	identity, ok := state.identities[username]
	if !ok || oldPassword != identity.password {
		return ErrNotFound
	}
	if fake.totpCodeFor(state, username) != "" {
		return &TOTPChallengeError{Username: username}
	}

	state.identities[username] = fakeIdentity{password: newPassword, pool: identity.pool, isAdmin: identity.isAdmin}

	return nil
}

// GetVNCTicket returns a fabricated ticket; only the opaque store token may reach the browser.
func (Fake) GetVNCTicket(_ context.Context, _ string, _ int, _ string) (VNCProxyTicket, error) {
	return VNCProxyTicket{Ticket: "fake-vnc-ticket", Port: 5901}, nil
}

// RelayConsole serves the fake RFB handshake directly on peer until close or cancellation.
func (Fake) RelayConsole(ctx context.Context, _ string, _ int, _ VNCProxyTicket, peer io.ReadWriteCloser) error {
	return rfbFakeServe(ctx, peer)
}

// GetTermProxy returns a fabricated serial ticket; only the opaque store token may reach the browser.
func (Fake) GetTermProxy(_ context.Context, _ string, _ int, _ string) (TermProxyTicket, error) {
	return TermProxyTicket{Ticket: "fake-term-ticket", Port: 5902}, nil
}

// RelaySerial echoes browser bytes as Proxmox-style serial frames until close or cancellation.
func (Fake) RelaySerial(ctx context.Context, _ string, _ int, _ TermProxyTicket, peer io.ReadWriteCloser) error {
	return serialFakeServe(ctx, peer)
}

// GetCloudInitConfig implements CloudInitReader with live per-VM fake state.
func (fake Fake) GetCloudInitConfig(_ context.Context, node string, vmid int) (CloudInitConfig, error) {
	state := fake.stateOrDefault()
	state.vmMu.RLock()
	defer state.vmMu.RUnlock()

	if state.findVM(node, vmid) < 0 {
		return CloudInitConfig{}, ErrNotFound
	}

	config, ok := state.cloudInitConfigs[fakeCloudInitKey{node: node, vmid: vmid}]
	if !ok {
		return CloudInitConfig{IPMode: CloudInitIPModeDHCP}, nil
	}

	return cloneCloudInitConfig(config), nil
}

// fakeUsage returns deterministic per-VM load so dashboard ranking has stable demo data.
func fakeUsage(vm VM) (float64, int64) {
	if vm.Status != VMRunning {
		return 0, 0
	}

	const spread = 97

	share := float64((vm.VMID*37)%spread+1) / 100

	return share, int64(float64(vm.MemoryTotal) * (1 - share/2))
}

// SelfServiceBlocked reads the current fake account role.
func (fake Fake) SelfServiceBlocked(_ context.Context, username string) (bool, error) {
	if fake.unavailable() {
		return false, ErrUnreachable
	}
	state := fake.stateOrDefault()
	state.identMu.RLock()
	defer state.identMu.RUnlock()
	return state.identities[username].isAdmin, nil
}

// VerifyTOTP completes a fake login without retaining the password.
func (fake Fake) VerifyTOTP(_ context.Context, challenge *TOTPChallengeError, code string) (Identity, error) {
	if fake.unavailable() {
		return Identity{}, ErrUnreachable
	}
	state := fake.stateOrDefault()
	state.identMu.RLock()
	defer state.identMu.RUnlock()
	user, ok := state.identities[challenge.Username]
	want := fake.totpCodeFor(state, challenge.Username)
	if !ok || want == "" || code != want {
		return Identity{}, ErrNotFound
	}
	return Identity{Username: challenge.Username, Pool: user.pool, IsAdmin: user.isAdmin}, nil
}
