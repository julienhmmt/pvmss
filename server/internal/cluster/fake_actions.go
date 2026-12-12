//nolint:wsl_v5 // fake state methods keep mutation and call recording adjacent
package cluster

import (
	"context"
	"fmt"
	"slices"
)

// Action applies a power transition and records it in the fake call log.
// Status-incompatible transitions are rejected the way real Proxmox rejects them.
func (fake Fake) Action(_ context.Context, node string, vmid int, action string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := slices.IndexFunc(state.vms, func(v VM) bool { return v.VMID == vmid && v.Node == node })
	if idx < 0 {
		return ErrNotFound
	}

	status := state.vms[idx].Status
	if err := validateTransition(action, status); err != nil {
		return err
	}

	switch action {
	case actionStart, actionReboot, actionReset, actionResume:
		state.vms[idx].Status = VMRunning
		state.vms[idx].Uptime = fakeUptimeOnStart
	case actionStop, actionShutdown:
		state.vms[idx].Status = VMStopped
		state.vms[idx].Uptime = 0
	case actionPause:
		state.vms[idx].Status = VMPaused
	default:
		return ErrInvalidAction
	}

	state.record(FakeCall{Node: node, VMID: vmid, Action: action})

	return nil
}

// VMStatus returns the fake VM state, including any injected Proxmox lock.
func (fake Fake) VMStatus(_ context.Context, node string, vmid int) (VMLiveStatus, error) {
	state := fake.stateOrDefault()
	state.vmMu.RLock()
	defer state.vmMu.RUnlock()

	idx := slices.IndexFunc(state.vms, func(v VM) bool { return v.VMID == vmid && v.Node == node })
	if idx < 0 {
		return VMLiveStatus{}, ErrNotFound
	}

	return VMLiveStatus{
		Status: state.vms[idx].Status,
		Lock:   state.vmLocks[vmid],
		Uptime: state.vms[idx].Uptime,
	}, nil
}

// SetVMLock injects a Proxmox lock name on a VM for testing retry-on-lock
// and the lock field in VMLiveStatus. An empty lockName clears it.
func (fake Fake) SetVMLock(vmid int, lockName string) {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()
	if lockName == "" {
		delete(state.vmLocks, vmid)
	} else {
		state.vmLocks[vmid] = lockName
	}
}

// validateTransition mirrors Proxmox's refusal of status-incompatible power actions.
func validateTransition(action string, status VMStatus) error {
	switch action {
	case actionStart:
		if status == VMRunning {
			return fmt.Errorf("%w: vm already running", ErrInvalidStateTransition)
		}
	case actionStop, actionShutdown:
		if status == VMStopped {
			return fmt.Errorf("%w: vm already stopped", ErrInvalidStateTransition)
		}
	case actionReboot, actionReset:
		if status == VMStopped {
			return fmt.Errorf("%w: vm is not running", ErrInvalidStateTransition)
		}
	case actionPause:
		if status != VMRunning {
			return fmt.Errorf("%w: vm is not running", ErrInvalidStateTransition)
		}
	case actionResume:
		if status != VMPaused {
			return fmt.Errorf("%w: vm is not paused", ErrInvalidStateTransition)
		}
	}

	return nil
}

// Delete removes a stopped fake VM irreversibly; a running VM returns ErrVMRunning, mirroring Proxmox.
func (fake Fake) Delete(_ context.Context, node string, vmid int) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := slices.IndexFunc(state.vms, func(v VM) bool { return v.VMID == vmid && v.Node == node })
	if idx < 0 {
		return ErrNotFound
	}

	if state.vms[idx].Status == VMRunning {
		return ErrVMRunning
	}

	state.vms = slices.Delete(state.vms, idx, idx+1)

	state.record(FakeCall{Node: node, VMID: vmid, Action: actionDelete})

	return nil
}

// ClearDescription clears the fake VM description and records the write.
func (fake Fake) ClearDescription(_ context.Context, node string, vmid int) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := slices.IndexFunc(state.vms, func(v VM) bool { return v.VMID == vmid && v.Node == node })
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].Description = ""
	state.record(FakeCall{Node: node, VMID: vmid, Action: "patch"})

	return nil
}

// Patch updates non-empty name and description fields in the fake dataset.
func (fake Fake) Patch(_ context.Context, node string, vmid int, name, description string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := slices.IndexFunc(state.vms, func(v VM) bool { return v.VMID == vmid && v.Node == node })
	if idx < 0 {
		return ErrNotFound
	}

	if name != "" {
		state.vms[idx].Name = name
	}

	if description != "" {
		state.vms[idx].Description = description
	}

	state.record(FakeCall{Node: node, VMID: vmid, Action: "patch", Name: name})

	return nil
}

// AddDisk appends a disk at the next free bus index and records the write.
func (fake Fake) AddDisk(_ context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error) {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return "", ErrNotFound
	}

	busIndex := nextBusIndex(state.vms[idx].Disks, DiskBus(bus))
	key := fmt.Sprintf("%s%d", bus, busIndex)
	state.vms[idx].Disks = append(state.vms[idx].Disks, Disk{Key: key, Bus: DiskBus(bus), BusIndex: busIndex, Storage: storage, SizeGB: sizeGB})
	state.vms[idx].DiskTotal += int64(sizeGB) * 1024 * 1024 * 1024
	state.record(FakeCall{Node: node, VMID: vmid, Action: "add_disk", DiskKey: key, Bus: bus, Storage: storage, SizeGB: sizeGB})

	return key, nil
}

// ResizeDisk updates a fake disk size and its VM total.
func (fake Fake) ResizeDisk(_ context.Context, node string, vmid int, diskKey string, sizeGB int) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	for diskIndex := range state.vms[idx].Disks {
		if state.vms[idx].Disks[diskIndex].Key != diskKey {
			continue
		}

		previous := state.vms[idx].Disks[diskIndex].SizeGB
		state.vms[idx].Disks[diskIndex].SizeGB = sizeGB
		state.vms[idx].DiskTotal += int64(sizeGB-previous) * 1024 * 1024 * 1024
		state.record(FakeCall{Node: node, VMID: vmid, Action: "resize_disk", DiskKey: diskKey, SizeGB: sizeGB})

		return nil
	}

	return ErrNotFound
}

// DeleteDisk removes a fake disk and updates its VM total.
func (fake Fake) DeleteDisk(_ context.Context, node string, vmid int, diskKey string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	for diskIndex, disk := range state.vms[idx].Disks {
		if disk.Key != diskKey {
			continue
		}

		state.vms[idx].Disks = slices.Delete(state.vms[idx].Disks, diskIndex, diskIndex+1)
		state.vms[idx].DiskTotal -= int64(disk.SizeGB) * 1024 * 1024 * 1024

		state.record(FakeCall{Node: node, VMID: vmid, Action: "delete_disk", DiskKey: diskKey})

		return nil
	}

	return ErrNotFound
}

// SetCDROM replaces the fake VM CD-ROM state.
func (fake Fake) SetCDROM(_ context.Context, node string, vmid int, cdrom CDROMState) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].CDROM = cdrom

	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_cdrom"})

	return nil
}

// SetBootOrder replaces the fake boot order; an empty order restores Proxmox defaults.
func (fake Fake) SetBootOrder(_ context.Context, node string, vmid int, order []string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].BootOrder = append([]string(nil), order...)

	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_boot_order", BootOrder: append([]string(nil), order...)})

	return nil
}

// UpdateNetwork replaces the fake VM network interfaces.
func (fake Fake) UpdateNetwork(_ context.Context, node string, vmid int, interfaces []NetworkInterface) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].NetworkInterfaces = CloneNetworkInterfaces(interfaces)

	state.record(FakeCall{Node: node, VMID: vmid, Action: "update_network"})

	return nil
}

// UpdateHardware replaces the fake CPU, memory, and tag fields.
func (fake Fake) UpdateHardware(_ context.Context, node string, vmid, sockets, cores, memoryMB int, tags []string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].Sockets = sockets
	state.vms[idx].Cores = cores
	state.vms[idx].CPUCores = sockets * cores
	state.vms[idx].MemoryTotal = int64(memoryMB) * 1024 * 1024

	state.vms[idx].Tags = append([]string(nil), tags...)

	state.record(FakeCall{Node: node, VMID: vmid, Action: "update_hardware", Sockets: sockets, Cores: cores, MemoryMB: memoryMB})

	return nil
}

// SetTags replaces only the fake VM tags, leaving hardware untouched.
func (fake Fake) SetTags(_ context.Context, node string, vmid int, tags []string) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].Tags = append([]string(nil), tags...)

	state.record(FakeCall{Node: node, VMID: vmid, Action: "set_tags"})

	return nil
}

// EnableSerial marks the fake VM as having a serial port.
func (fake Fake) EnableSerial(_ context.Context, node string, vmid int) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].HasSerial = true

	state.record(FakeCall{Node: node, VMID: vmid, Action: "enable_serial"})

	return nil
}

// ReadFirmwareConfig returns the firmware state stored on the fake VM.
func (fake Fake) ReadFirmwareConfig(_ context.Context, node string, vmid int) (FirmwareConfig, error) {
	state := fake.stateOrDefault()
	state.vmMu.RLock()
	defer state.vmMu.RUnlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return FirmwareConfig{}, ErrNotFound
	}

	v := state.vms[idx]
	return FirmwareConfig{
		BIOS:       v.BIOS,
		Machine:    v.Machine,
		HasEFIDisk: v.EFIDisk,
		HasTPM:     v.TPMState,
		SecureBoot: v.SecureBoot,
	}, nil
}

// SetFakeSecureBoot marks a fake VM as Secure Boot enabled so retrofit refusal paths stay covered.
func SetFakeSecureBoot(vmid int) {
	state := defaultState()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	for i := range state.vms {
		if state.vms[i].VMID == vmid {
			state.vms[i].SecureBoot = true

			return
		}
	}
}

// RetrofitToSeaBIOS clears the fake UEFI and TPM firmware state after caller validation.
func (fake Fake) RetrofitToSeaBIOS(_ context.Context, node string, vmid int) error {
	state := fake.stateOrDefault()
	state.vmMu.Lock()
	defer state.vmMu.Unlock()

	idx := state.findVM(node, vmid)
	if idx < 0 {
		return ErrNotFound
	}

	state.vms[idx].BIOS = ""
	state.vms[idx].Machine = ""
	state.vms[idx].EFIDisk = false
	state.vms[idx].TPMState = false
	state.vms[idx].SecureBoot = false

	state.record(FakeCall{Node: node, VMID: vmid, Action: "retrofit_seabios"})

	return nil
}

func nextBusIndex(disks []Disk, bus DiskBus) int {
	index := 0
	for _, disk := range disks {
		if disk.Bus == bus && disk.BusIndex >= index {
			index = disk.BusIndex + 1
		}
	}

	return index
}

// FakeCalls returns a copy of the recorded write calls since the last reset.
func FakeCalls() []FakeCall {
	return defaultState().calls()
}

// ClearFakeCalls empties the default fake call log without touching its dataset.
func ClearFakeCalls() {
	state := defaultState()
	state.callMu.Lock()
	state.callLog = nil
	state.callMu.Unlock()
}

// FakeCallsFor returns the calls recorded for one VMID.
func FakeCallsFor(vmid int) []FakeCall {
	all := FakeCalls()

	out := make([]FakeCall, 0, len(all))
	for _, c := range all {
		if c.VMID == vmid {
			out = append(out, c)
		}
	}

	return out
}
