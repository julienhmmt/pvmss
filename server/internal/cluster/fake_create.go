package cluster

import (
	"context"
	"fmt"
	"strconv"
)

type fakeTask struct {
	upid       string
	polls      int
	onComplete func()
	onError    func()
	log        []string
}

// NextVMID allocates monotonically increasing ids so concurrent creations stay distinct.
func (fake Fake) NextVMID(_ context.Context) (int, error) {
	state := fake.stateOrDefault()
	state.createMu.Lock()
	defer state.createMu.Unlock()

	state.vmMu.RLock()

	floor := state.vmidFloor()

	state.vmMu.RUnlock()

	if state.nextVMID < floor {
		state.nextVMID = floor
	}

	vmid := state.nextVMID
	state.nextVMID++

	return vmid, nil
}

// CreateVM records the VM immediately and returns a poll-counted creation task.
func (fake Fake) CreateVM(_ context.Context, spec VMSpec) (string, error) {
	state := fake.stateOrDefault()

	state.createMu.Lock()
	if state.createErr != nil {
		err := state.createErr
		if state.createErrCount > 0 {
			state.createErrCount--
			if state.createErrCount == 0 {
				state.createErr = nil
			}
		}
		state.createMu.Unlock()

		return "", err
	}
	state.createMu.Unlock()

	state.vmMu.Lock()

	status := VMStopped
	if spec.StartAfterCreate {
		status = VMRunning
	}

	// Mirror real creation so post-create operations have the spec disks to act on.
	var (
		diskTotal int64
		disks     []Disk
	)

	busIndex := make(map[string]int, len(spec.Disks))
	for _, specDisk := range spec.Disks {
		if specDisk.Storage == "" {
			continue
		}

		diskTotal += int64(specDisk.SizeGB) * 1024 * 1024 * 1024
		index := busIndex[specDisk.Bus]
		busIndex[specDisk.Bus]++
		disks = append(disks, Disk{
			Key: specDisk.Bus + strconv.Itoa(index), Bus: DiskBus(specDisk.Bus), BusIndex: index,
			Storage: specDisk.Storage, SizeGB: specDisk.SizeGB,
		})
	}

	nics := make([]NetworkInterface, 0, len(spec.Network))
	for _, nic := range spec.Network {
		nics = append(nics, NetworkInterface{
			Model: nic.Model, Bridge: nic.Bridge, VLAN: nic.VLAN,
			Firewall: nic.Firewall, MAC: nic.MAC, RateMbps: nic.RateMbps,
		})
	}

	// Mirror the real UEFI form handling for observable parity.
	isUEFI := spec.BIOS == biosOVMF

	var machine string
	if isUEFI {
		machine = resolveUEFIMachine(spec.Machine)
	}

	osType := spec.OSType
	if osType == "" {
		osType = linuxOSType
	}

	state.vms = append(state.vms, VM{
		VMID:              spec.VMID,
		Name:              spec.Name,
		Node:              spec.Node,
		Status:            status,
		Pool:              spec.Pool,
		Tags:              append([]string(nil), spec.Tags...),
		OSType:            osType,
		Sockets:           spec.Sockets,
		Cores:             spec.CPUCores,
		CPUCores:          spec.Sockets * spec.CPUCores,
		MemoryTotal:       int64(spec.MemoryMB) * 1024 * 1024,
		DiskTotal:         diskTotal,
		Disks:             disks,
		NetworkInterfaces: nics,
		CDROM:             cdromFromSpec(spec),
		BootOrder:         bootOrderFromSpec(spec),
		BIOS:              spec.BIOS,
		Machine:           machine,
		EFIDisk:           isUEFI,
		TPMState:          isUEFI && spec.TPM,
		Agent:             true,
	})

	// The real create path enables the guest agent, so the fake cloud-init state does too.
	if state.cloudInitConfigs == nil {
		state.cloudInitConfigs = make(map[fakeCloudInitKey]CloudInitConfig)
	}

	state.cloudInitConfigs[fakeCloudInitKey{node: spec.Node, vmid: spec.VMID}] = CloudInitConfig{Agent: true, IPMode: CloudInitIPModeDHCP}

	state.vmMu.Unlock()

	upid := fmt.Sprintf("UPID:%s:%08X:%08X:%08X:qmcreate:%d:pvmss@pve:", spec.Node, spec.VMID, 0x10000000+spec.VMID, 0x20000000+spec.VMID, spec.VMID)

	state.createMu.Lock()
	if state.tasks == nil {
		state.tasks = make(map[string]*fakeTask)
	}

	state.tasks[upid] = &fakeTask{upid: upid, log: []string{"allocating disk...", "starting qmcreate..."}}
	state.createMu.Unlock()

	state.record(FakeCall{Node: spec.Node, VMID: spec.VMID, Action: "create", Name: spec.Name})

	return upid, nil
}

// TaskStatus reports running for the first two polls and ok from the third, with no wall-clock dependency.
func (fake Fake) TaskStatus(_ context.Context, upid string) (TaskStatus, error) {
	state := fake.stateOrDefault()
	state.createMu.Lock()

	task, ok := state.tasks[upid]
	if !ok {
		state.createMu.Unlock()
		return TaskStatus{}, ErrNotFound
	}

	if state.taskErr != "" && task.polls == 0 {
		task.polls++

		exitMsg := state.taskErr
		state.taskErr = ""

		log := append([]string(nil), task.log...)
		log = append(log, "TASK ERROR: "+exitMsg)

		onError := task.onError
		task.onError = nil
		state.createMu.Unlock()

		if onError != nil {
			onError()
		}

		return TaskStatus{UPID: upid, State: TaskError, ExitMessage: exitMsg, Log: log}, nil
	}

	task.polls++

	log := append([]string(nil), task.log...)
	if task.polls < 3 {
		state.createMu.Unlock()
		return TaskStatus{UPID: upid, State: TaskRunning, Log: log}, nil
	}

	onComplete := task.onComplete
	task.onComplete = nil
	state.createMu.Unlock()

	if onComplete != nil {
		onComplete()
	}

	log = append(log, "TASK OK")

	return TaskStatus{UPID: upid, State: TaskOK, Log: log}, nil
}

// CloneVM registers a task and materializes the clone only when the task completes, matching Proxmox.
// The inherited template disk lets the caller resize it after task completion.
func (fake Fake) CloneVM(_ context.Context, spec CloneSpec) (string, error) {
	state := fake.stateOrDefault()

	nics := state.sourceNICs(spec.SourceVMID)

	upid := fmt.Sprintf("UPID:%s:%08X:%08X:%08X:qmclone:%d:pvmss@pve:", spec.SourceNode, spec.NewVMID, 0x10000000+spec.NewVMID, 0x20000000+spec.NewVMID, spec.NewVMID)

	disks, diskTotal := fakeCloneDisks(spec)

	state.createMu.Lock()
	if state.tasks == nil {
		state.tasks = make(map[string]*fakeTask)
	}

	state.tasks[upid] = &fakeTask{
		upid: upid,
		log:  []string{"cloning disk...", "starting qmclone..."},
		onComplete: func() {
			state.vmMu.Lock()
			state.vms = append(state.vms, VM{
				VMID:      spec.NewVMID,
				Name:      spec.Name,
				Node:      spec.SourceNode,
				Pool:      spec.Pool,
				Status:    VMStopped,
				Tags:      []string{"pvmss"},
				OSType:    linuxOSType,
				Sockets:   1,
				Disks:     disks,
				DiskTotal: diskTotal,

				NetworkInterfaces: nics,
			})
			state.vmMu.Unlock()
		},
	}
	state.createMu.Unlock()

	state.record(FakeCall{Node: spec.SourceNode, VMID: spec.NewVMID, Action: "clone", Name: spec.Name, Pool: spec.Pool, Full: spec.Full, Storage: spec.Storage})

	return upid, nil
}

// sourceNICs returns the network cards a clone inherits from a template or a VM.
func (state *fakeState) sourceNICs(vmid int) []NetworkInterface {
	state.vmMu.RLock()
	defer state.vmMu.RUnlock()

	for _, tmpl := range fakeTemplates {
		if tmpl.VMID == vmid {
			return CloneNetworkInterfaces(tmpl.NetworkInterfaces)
		}
	}

	for _, machine := range state.vms {
		if machine.VMID == vmid {
			return CloneNetworkInterfaces(machine.NetworkInterfaces)
		}
	}

	return nil
}

// fakeCloneDisks moves every copied disk only for a full clone with a target storage.
func fakeCloneDisks(spec CloneSpec) ([]Disk, int64) {
	if len(spec.SourceDisks) == 0 {
		disk := fallbackCloneDisk(spec)

		return []Disk{disk}, int64(disk.SizeGB) * 1024 * 1024 * 1024
	}

	disks := make([]Disk, 0, len(spec.SourceDisks))

	var total int64

	for _, sourceDisk := range spec.SourceDisks {
		disk := sourceDisk
		if spec.Full && spec.Storage != "" {
			disk.Storage = spec.Storage
		}

		disks = append(disks, disk)
		total += int64(disk.SizeGB) * 1024 * 1024 * 1024
	}

	return disks, total
}

// fallbackCloneDisk provides one small resizable boot disk when the source layout is unknown.
func fallbackCloneDisk(spec CloneSpec) Disk {
	diskStorage := spec.Storage
	if diskStorage == "" {
		diskStorage = "local-lvm"
	}

	diskBus := DiskBus(spec.DiskBus)
	if diskBus == "" {
		diskBus = DiskBusSCSI
	}

	return Disk{Key: string(diskBus) + "0", Bus: diskBus, BusIndex: 0, Storage: diskStorage, SizeGB: 8}
}

// cdromFromSpec returns the CD-ROM state a real create would leave.
func cdromFromSpec(spec VMSpec) CDROMState {
	if spec.ISO == nil {
		return CDROMState{State: CDROMAbsent}
	}

	return CDROMState{State: CDROMMounted, ISOVolID: spec.ISO.Storage + ":iso/" + spec.ISO.File}
}

// bootOrderFromSpec mirrors proxmox_create.go's setBootOrderForm: disk first,
// then the CD-ROM when an ISO is present.
func bootOrderFromSpec(spec VMSpec) []string {
	var order []string

	if len(spec.Disks) > 0 && spec.Disks[0].Storage != "" {
		order = append(order, spec.Disks[0].Bus+"0")
	}

	if spec.ISO != nil {
		order = append(order, cdromDiskKey)
	}

	return order
}

// UsedVMIDs lists the ids of the fake's mutable dataset.
func (fake Fake) UsedVMIDs(_ context.Context) ([]int, error) {
	state := fake.stateOrDefault()

	state.vmMu.RLock()
	defer state.vmMu.RUnlock()

	ids := make([]int, 0, len(state.vms))
	for _, v := range state.vms {
		ids = append(ids, v.VMID)
	}

	return ids, nil
}
