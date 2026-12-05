package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// NextVMID implements Creator via GET /cluster/nextid - the single
// allocation point, delegated to Proxmox's own cluster-wide counter
// rather than reimplemented client-side. The endpoint returns the smallest
// free ID at call time without reserving it, so two concurrent creations can
// collide; the caller handles ErrVMIDTaken by retrying.
func (p Proxmox) NextVMID(ctx context.Context) (int, error) {
	raw, err := p.rest().do(ctx, http.MethodGet, "/cluster/nextid", nil)
	if err != nil {
		return 0, err
	}

	var value any
	if err := decodeData(raw, &value); err != nil {
		return 0, fmt.Errorf("decode next vmid: %w", err)
	}

	switch v := value.(type) {
	case string:
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, fmt.Errorf("parse next vmid %q: %w", v, err)
		}

		return n, nil
	case float64:
		return int(v), nil
	default:
		return 0, fmt.Errorf("unexpected next vmid payload: %v", value)
	}
}

// CreateVM implements Creator via POST /nodes/{node}/qemu. spec's Sockets
// and CPUCores values become the Proxmox form's sockets and cores keys -
// matching how VM.CPUCores is itself derived elsewhere (fake.go's
// UpdateHardware: CPUCores = sockets * cores). Proxmox's own start=1 param
// folds the initial boot into the same task rather than a separate Action
// call, exactly.
func (p Proxmox) CreateVM(ctx context.Context, spec VMSpec) (string, error) {
	form := url.Values{
		"vmid":    {strconv.Itoa(spec.VMID)},
		"name":    {spec.Name},
		"sockets": {strconv.Itoa(spec.Sockets)},
		"cores":   {strconv.Itoa(spec.CPUCores)},
		"memory":  {strconv.Itoa(spec.MemoryMB)},
	}

	if spec.Pool != "" {
		form.Set("pool", spec.Pool)
	}

	if len(spec.Tags) > 0 {
		form.Set("tags", strings.Join(spec.Tags, ";"))
	}

	// Always pick the controller explicitly: Proxmox otherwise defaults to the
	// emulated LSI 53C895A, which also applies to SCSI disks added later.
	form.Set("scsihw", scsiController)

	// cpu is always sent: the API default kvm64 cannot boot Windows 11 24H2.
	cpuType := spec.CPUType
	if cpuType == "" {
		cpuType = CPUTypeV2AES
	}

	form.Set("cpu", cpuType)

	setDiskFormKeys(form, spec)

	// Enable the QEMU guest agent. Without agent=1 in the config, every
	// /agent/* endpoint returns an error - which silently disables
	// guest network discovery on every VM PVMSS creates - and
	// shutdown/reboot fall back to ACPI alone.
	form.Set("agent", "1")

	// ostype tunes Proxmox's own defaults (clock source, default drivers).
	// Empty falls back to Linux.
	ostype := spec.OSType
	if ostype == "" {
		ostype = linuxOSType
	}

	form.Set("ostype", ostype)

	// Explicit boot order built only from the devices this spec actually
	// created - a hardcoded order naming a device that is absent makes the
	// VM unbootable.
	setBootOrderForm(form, spec)

	for i, nic := range spec.Network {
		if nic.Bridge == "" {
			continue
		}

		// Pass VLAN, Firewall, MAC, and RateMbps through to
		// the encoder. Firewall is always true (imposed, not exposed).
		// VLAN is the admin-imposed isolation tag.
		form.Set(fmt.Sprintf("net%d", i), encodeNetValue(NetworkInterface{
			Model: nic.Model, Bridge: nic.Bridge, VLAN: nic.VLAN,
			Firewall: true, MAC: nic.MAC, RateMbps: nic.RateMbps,
		}))
	}

	// Always provision a serial port (serial0) backed by a socket. This makes
	// the PVMSS Text/serial console work out of the box for every VM - without
	// it, Proxmox opens the termproxy tunnel and immediately closes it (EOF),
	// which surfaces as a black screen in the serial console. A socket-backed
	// serial port needs no host device and is safe to add unconditionally.
	form.Set("serial0", "socket")

	if spec.ISO != nil {
		form.Set(cdromDiskKey, fmt.Sprintf("%s:iso/%s,media=cdrom", spec.ISO.Storage, spec.ISO.File))
	}

	// UEFI (bios=ovmf) and TPM 2.0.
	setUEFIFormKeys(form, spec)

	if spec.StartAfterCreate {
		form.Set("start", "1")
	}

	raw, err := p.rest().do(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(spec.Node)), form)
	if err != nil {
		return "", wrapVMIDCollision(err)
	}

	var upid string
	if err := decodeData(raw, &upid); err != nil {
		return "", fmt.Errorf("decode create task: %w", err)
	}

	return upid, nil
}

// setDiskFormKeys emits one disk form key per spec disk, named by its bus and
// its position on that bus (<bus><index>). Disks with no storage are skipped.
// Extracted from CreateVM to keep its cyclomatic complexity under gocyclo's
// ceiling.
func setDiskFormKeys(form url.Values, spec VMSpec) {
	busIndex := make(map[string]int, len(spec.Disks))

	for _, disk := range spec.Disks {
		if disk.Storage == "" {
			continue
		}

		// import-from requires Proxmox's special <storage>:0 target syntax -
		// a non-zero size is rejected outright by check_drive_param
		// ("'import-from' requires special syntax"). The import lands at the
		// source image's size; the vm layer grows the disk to the requested
		// size after the create task completes (createFromImage).
		diskValue := fmt.Sprintf("%s:%d,discard=on", disk.Storage, disk.SizeGB)

		// Iothread is gated on SCSI - it is not supported
		// on virtio/IDE/SATA and Proxmox silently ignores the option there,
		// but emitting it only where it works keeps the form clean. The
		// controller must be virtio-scsi-single for iothread to be honored;
		// virtio-scsi-pci makes Proxmox drop it with a warning.
		if disk.Bus == string(DiskBusSCSI) {
			diskValue += ",iothread=1"
		}

		form.Set(disk.Bus+strconv.Itoa(busIndex[disk.Bus]), diskValue)
		busIndex[disk.Bus]++
	}
}

// setBootOrderForm emits boot=order=<devices> built only from the devices the
// spec actually created. A hardcoded order naming an absent device
// makes the VM unbootable, so the disk bus key is added only when storage is
// set and the cdrom key only when an ISO is mounted. The disk goes first: an
// empty disk falls through to the installer, and once the OS is installed the
// VM boots from the disk even with the ISO still mounted, so a reboot never
// restarts the install.
func setBootOrderForm(form url.Values, spec VMSpec) {
	var bootOrder []string

	if len(spec.Disks) > 0 && spec.Disks[0].Storage != "" {
		bootOrder = append(bootOrder, spec.Disks[0].Bus+"0")
	}

	if spec.ISO != nil {
		bootOrder = append(bootOrder, cdromDiskKey)
	}

	if len(bootOrder) > 0 {
		form.Set("boot", "order="+strings.Join(bootOrder, ";"))
	}
}

// resolveUEFIMachine forces q35 (UEFI requires q35 - pegaprox rule) unless
// the caller already specified a non-i440fx/pc machine type. Shared with the
// fake dataset so it mirrors the real create path exactly.
func resolveUEFIMachine(machine string) string {
	if machine == "" || machine == "i440fx" || machine == "pc" {
		return "q35"
	}

	return machine
}

// setUEFIFormKeys emits the UEFI/TPM form keys when BIOS is ovmf: machine is
// forced to q35 (pegaprox rule), efidisk0 is provisioned on the disk's
// storage, and tpmstate0 is added when TPM is set - never omitted silently
// (the pegaprox preset bug where tpm_version was set without tpm_storage).
// Extracted from CreateVM to keep its cyclomatic complexity under gocyclo's
// ceiling.
//
// Secure Boot is never enabled, hence the hardcoded pre-enrolled-keys=0.
// That option is what copies Microsoft's keys into the EFI vars, which turns
// signature verification on. PVMSS creates VMs from an arbitrary
// administrator-approved ISO, and most Linux install media is unsigned -
// Arch's official image states outright that it does not support Secure Boot.
// An unsigned ISO then never reaches its installer: OVMF refuses the
// bootloader and drops to the UEFI shell, with no way to recover from inside
// the guest. Only media signed with Microsoft's CA (Windows, and the big
// enterprise distros) boots, and PVMSS cannot know which of its approved ISOs
// those are. With an empty key store the firmware stays in Setup Mode, so
// UEFI still works (GPT, EFI vars, q35) and any EFI bootloader runs. An
// operator who genuinely needs Secure Boot for a Windows guest sets it in
// Proxmox itself, where the ISO's signing can be verified by hand.
func setUEFIFormKeys(form url.Values, spec VMSpec) {
	if spec.BIOS != biosOVMF {
		return
	}

	form.Set("bios", biosOVMF)
	form.Set("machine", resolveUEFIMachine(spec.Machine))

	efiStorage := ""
	if len(spec.Disks) > 0 {
		efiStorage = spec.Disks[0].Storage
	}

	if efiStorage == "" {
		efiStorage = "local-lvm"
	}

	form.Set("efidisk0", efiStorage+":1,efitype=4m,pre-enrolled-keys=0")

	if spec.TPM {
		form.Set("tpmstate0", efiStorage+":1,version=v2.0")
	}
}

// wrapVMIDCollision inspects a Proxmox error for a VMID-already-exists
// rejection and wraps it with ErrVMIDTaken so the caller can retry with a
// fresh VMID. Proxmox returns HTTP 500 with a body like
// {"errors":{"vmid":"VMID '100' already exists"}}; the low-level client
// flattens that into a single error string, so a substring match is the
// only detection available without re-parsing the raw body.
func wrapVMIDCollision(err error) error {
	if err == nil {
		return nil
	}

	if strings.Contains(err.Error(), "already exists") {
		return fmt.Errorf("%w: %w", ErrVMIDTaken, err)
	}

	return err
}

// TaskStatus implements Creator. The node a task ran on is embedded in its
// own UPID ("UPID:<node>:..."), which is how the Proxmox API itself expects
// task status to be looked up - there is no node-independent endpoint.
func (p Proxmox) TaskStatus(ctx context.Context, upid string) (TaskStatus, error) {
	node, err := proxmoxUPIDNode(upid)
	if err != nil {
		return TaskStatus{}, err
	}

	rest := p.rest()

	raw, err := rest.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/tasks/%s/status", url.PathEscape(node), url.PathEscape(upid)), nil)
	if err != nil {
		return TaskStatus{}, err
	}

	var status struct {
		Status     string `json:"status"`     // "running" | "stopped"
		ExitStatus string `json:"exitstatus"` // "OK" on success; present only once stopped
	}
	if err := decodeData(raw, &status); err != nil {
		return TaskStatus{}, fmt.Errorf("decode task status: %w", err)
	}

	// Best-effort: a log fetch failure should not hide the actual task state.
	log, _ := proxmoxTaskLog(ctx, rest, node, upid)

	result := TaskStatus{UPID: upid, Log: log}

	switch {
	case status.Status == string(VMRunning):
		result.State = TaskRunning
	case status.ExitStatus == "OK" || strings.HasPrefix(status.ExitStatus, "WARNINGS"):
		// PVE returns WARNINGS for benign conditions (NUMA mismatch, local
		// disks) - both references accept it as success.
		result.State = TaskOK
		if strings.HasPrefix(status.ExitStatus, "WARNINGS") {
			result.Warnings = status.ExitStatus
		}
	default:
		result.State = TaskError
		result.ExitMessage = status.ExitStatus
	}

	return result, nil
}

func proxmoxUPIDNode(upid string) (string, error) {
	parts := strings.Split(upid, ":")
	if len(parts) < 2 || parts[0] != "UPID" || parts[1] == "" {
		return "", fmt.Errorf("%w: malformed upid %q", ErrNotFound, upid)
	}

	return parts[1], nil
}

func proxmoxTaskLog(ctx context.Context, rest proxmoxRESTClient, node, upid string) ([]string, error) {
	raw, err := rest.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/tasks/%s/log", url.PathEscape(node), url.PathEscape(upid)), nil)
	if err != nil {
		return nil, err
	}

	var rows []struct {
		T string `json:"t"`
	}
	if err := decodeData(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode task log: %w", err)
	}

	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, row.T)
	}

	return lines, nil
}

// UsedVMIDs lists every qemu and lxc id the cluster reports, whoever created
// it (GET /cluster/resources?type=vm).
func (p Proxmox) UsedVMIDs(ctx context.Context) ([]int, error) {
	raw, err := p.rest().do(ctx, http.MethodGet, proxmoxClusterResourcesPath, url.Values{proxmoxResourceTypeParam: {"vm"}})
	if err != nil {
		return nil, err
	}

	var rows []proxmoxResourceRow
	if err := decodeData(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode used vmids: %w", err)
	}

	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.VMID)
	}

	return ids, nil
}
