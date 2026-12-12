package cluster

import (
	"context"
	"fmt"
	"strconv"
)

// Fake implementation of Creator. Task completion is poll-count-based,
// not wall-clock: a task reports running for its
// first two TaskStatus queries and ok from the third, so go test -race stays
// instant and deterministic while the browser demo still shows a visible
// in-progress state (the frontend's poll interval paces observation).

// fakeTask tracks one in-flight creation's poll count.
type fakeTask struct {
	upid       string
	polls      int
	onComplete func()
	onError    func()
	log        []string
}

// NextVMID implements Creator. The counter starts above the dataset's highest
// VMID and only ever increases, so concurrent creations get distinct ids even
// before their CreateVM calls land (edge case: two tabs submitting at once).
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

// CreateVM implements Creator: the VM enters the fake's mutable dataset
// immediately (running when StartAfterCreate is set - folds the start into this same task) and
// a poll-counted task is registered under the
// returned UPID.
func (fake Fake) CreateVM(_ context.Context, spec VMSpec) (string, error) {
	state := fake.stateOrDefault()

	// Inject a CreateVM error when configured by the test.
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

	// The real create path materializes every spec disk, so the fake mirrors
	// it - otherwise post-create steps like ResizeDisk find no disk to grow.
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

	// Mirrors setUEFIFormKeys (proxmox_create.go) so fake-created VMs are
	// observable the same way a real create would be.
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

	// The real create path always sends agent=1 (proxmox_create.go), so a
	// fake-created VM carries an enabled guest agent even before any
	// cloud-init config is written - the password pre-flight reads it from
	// the config.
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

// TaskStatus implements Creator. Poll-count-based: running for a UPID's first
// two queries, ok from the third onward (deterministic, no sleeps).
// When SetFakeTaskError was called, the next registered task
// reports TaskError on its first poll instead of running.
func (fake Fake) TaskStatus(_ context.Context, upid string) (TaskStatus, error) {
	state := fake.stateOrDefault()
	state.createMu.Lock()

	task, ok := state.tasks[upid]
	if !ok {
		state.createMu.Unlock()
		return TaskStatus{}, ErrNotFound
	}

	// Inject a task error on the first poll when configured.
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

// CloneVM implements Creator: registers a poll-counted clone task under the
// returned UPID. The cloned VM enters the fake's mutable dataset
// on the third poll (TaskOK), via the task's onComplete callback - mirroring
// how a real Proxmox clone materializes the VM only after the task finishes.
// The fake VM inherits a template-sized disk so post-clone ResizeDisk can find
// it; the caller applies the actual resize via Writer.ResizeDisk after
// waitCreateTask returns.
func (fake Fake) CloneVM(_ context.Context, spec CloneSpec) (string, error) {
	state := fake.stateOrDefault()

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
			})
			state.vmMu.Unlock()
		},
	}
	state.createMu.Unlock()

	state.record(FakeCall{Node: spec.SourceNode, VMID: spec.NewVMID, Action: "clone", Name: spec.Name, Pool: spec.Pool, Full: spec.Full, Storage: spec.Storage})

	return upid, nil
}

// fakeCloneDisks returns the cloned disk layout. Full clones moving storage
// land every copied disk on the target; linked clones keep their source
// placement. Callers that predate SourceDisks keep the historical one-disk
// fallback.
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

// fallbackCloneDisk preserves the original fake behavior for direct CloneVM
// callers that do not know the source layout: one small boot disk the caller
// can resize after the clone task completes.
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

// cdromFromSpec builds the CD-ROM state a real Proxmox create would leave:
// mounted with the ISO volume ID when an ISO is provided, absent otherwise.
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
