package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// NextVMID delegates allocation to GET /cluster/nextid; collisions are retried because ids are not reserved.
func (p Proxmox) NextVMID(ctx context.Context) (int, error) {
	var value any
	if err := p.rest().read(ctx, http.MethodGet, "/cluster/nextid", nil, "next vmid", &value); err != nil {
		return 0, err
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

// CreateVM dispatches creation through POST /nodes/{node}/qemu and returns its task UPID.
// Proxmox start=1 folds the initial boot into this same task.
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

	spec.Disks = p.withDiskFormats(ctx, spec.Node, spec.Disks)
	setDiskFormKeys(form, spec)

	// Enable the guest agent: without agent=1, /agent/* calls fail and shutdown falls back to ACPI alone.
	form.Set("agent", "1")

	// ostype tunes Proxmox's clock and driver defaults; empty means Linux.
	ostype := spec.OSType
	if ostype == "" {
		ostype = "l26"
	}

	form.Set("ostype", ostype)

	setBootOrderForm(form, spec)

	for i, nic := range spec.Network {
		if nic.Bridge == "" {
			continue
		}

		form.Set(fmt.Sprintf("net%d", i), encodeNetValue(NetworkInterface{
			Model: nic.Model, Bridge: nic.Bridge, VLAN: nic.VLAN,
			Firewall: true, MAC: nic.MAC, RateMbps: nic.RateMbps,
		}))
	}

	// Always provision socket-backed serial0: without it Proxmox closes termproxy immediately,
	// which surfaces as a black serial console; the socket needs no host device.
	form.Set("serial0", "socket")

	if spec.ISO != nil {
		form.Set(cdromDiskKey, fmt.Sprintf("%s:iso/%s,media=cdrom", spec.ISO.Storage, spec.ISO.File))
	}

	setUEFIFormKeys(form, spec)

	if form.Has(tpmStateKey) && len(spec.Disks) > 0 {
		form.Set(tpmStateKey, form.Get(tpmStateKey)+formatOption(p.tpmFormat(ctx, spec.Disks[0].format)))
	}

	if spec.StartAfterCreate {
		form.Set("start", "1")
	}

	var upid string
	if err := p.rest().read(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu", url.PathEscape(spec.Node)), form, "create task", &upid); err != nil {
		return "", wrapVMIDCollision(err)
	}

	return upid, nil
}

// withDiskFormats returns the disks with their format, asking once per storage.
func (p Proxmox) withDiskFormats(ctx context.Context, node string, disks []DiskSpec) []DiskSpec {
	formats := map[string]string{}
	out := slices.Clone(disks)

	for i, disk := range out {
		format, known := formats[disk.Storage]
		if !known {
			format = p.diskFormat(ctx, node, disk.Storage, diskNew)
			formats[disk.Storage] = format
		}

		out[i].format = format
	}

	return out
}

func setDiskFormKeys(form url.Values, spec VMSpec) {
	busIndex := make(map[string]int, len(spec.Disks))

	for _, disk := range spec.Disks {
		if disk.Storage == "" {
			continue
		}

		diskValue := fmt.Sprintf("%s:%d,discard=on", disk.Storage, disk.SizeGB) + formatOption(disk.format)

		// Iothread only works on SCSI with virtio-scsi-single; other buses or controllers make Proxmox ignore it.
		if disk.Bus == string(DiskBusSCSI) {
			diskValue += ",iothread=1"
		}

		form.Set(disk.Bus+strconv.Itoa(busIndex[disk.Bus]), diskValue)
		busIndex[disk.Bus]++
	}
}

// setBootOrderForm emits only devices that exist; naming an absent device makes the VM unbootable.
// Disk precedes CD-ROM so an installed VM does not reboot into the installer.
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

// resolveUEFIMachine forces q35 for UEFI unless the caller selected another explicit machine type.
func resolveUEFIMachine(machine string) string {
	if machine == "" || machine == "i440fx" || machine == "pc" {
		return "q35"
	}

	return machine
}

// tpmStateKey is the config key of the TPM volume.
const tpmStateKey = "tpmstate0"

// setUEFIFormKeys forces q35 for OVMF and never silently omits TPM state.
//
// Secure Boot stays off because PVMSS cannot know whether an approved ISO is
// signed; an empty EFI key store keeps unsigned Linux installers bootable in
// Setup Mode. Operators who need Secure Boot can enable it in Proxmox after
// verifying the installation media.
func setUEFIFormKeys(form url.Values, spec VMSpec) {
	if spec.BIOS != biosOVMF {
		return
	}

	form.Set("bios", biosOVMF)
	form.Set("machine", resolveUEFIMachine(spec.Machine))

	efiStorage, format := "", ""
	if len(spec.Disks) > 0 {
		efiStorage, format = spec.Disks[0].Storage, spec.Disks[0].format
	}

	if efiStorage == "" {
		efiStorage = "local-lvm"
	}

	form.Set("efidisk0", efiStorage+":1,efitype=4m,pre-enrolled-keys=0"+formatOption(format))

	if spec.TPM {
		form.Set(tpmStateKey, efiStorage+":1,version=v2.0")
	}
}

// wrapVMIDCollision maps Proxmox's flattened HTTP 500 "already exists" message to ErrVMIDTaken;
// substring matching is the only signal available without the raw response body.
func wrapVMIDCollision(err error) error {
	if err == nil {
		return nil
	}

	if strings.Contains(err.Error(), "already exists") {
		return fmt.Errorf("%w: %w", ErrVMIDTaken, err)
	}

	return err
}

// TaskStatus reads the node embedded in the UPID because Proxmox has no node-independent task endpoint.
func (p Proxmox) TaskStatus(ctx context.Context, upid string) (TaskStatus, error) {
	node, err := proxmoxUPIDNode(upid)
	if err != nil {
		return TaskStatus{}, err
	}

	rest := p.rest()

	var status struct {
		Status     string `json:"status"`     // "running" | "stopped"
		ExitStatus string `json:"exitstatus"` // "OK" on success; present only once stopped
	}
	if err := rest.read(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/tasks/%s/status", url.PathEscape(node), url.PathEscape(upid)), nil, "task status", &status); err != nil {
		// Proxmox answers 400, not 404, for a task that is unknown or purged.
		if rejection, ok := errors.AsType[*RejectionError](err); ok && rejection.Status == http.StatusBadRequest {
			return TaskStatus{}, fmt.Errorf("%w: task %s", ErrNotFound, upid)
		}

		return TaskStatus{}, err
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

var upidNode = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)

func proxmoxUPIDNode(upid string) (string, error) {
	parts := strings.Split(upid, ":")
	// The UPID comes from the caller and pveproxy decodes escaped slashes
	// before routing, so nothing that could shape the path is let through.
	if len(parts) < 2 || parts[0] != "UPID" || !upidNode.MatchString(parts[1]) || strings.ContainsAny(upid, "/\\ \t\r\n") {
		return "", fmt.Errorf("%w: malformed upid %q", ErrNotFound, upid)
	}

	return parts[1], nil
}

func proxmoxTaskLog(ctx context.Context, rest proxmoxRESTClient, node, upid string) ([]string, error) {
	var rows []struct {
		T string `json:"t"`
	}
	if err := rest.read(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/tasks/%s/log", url.PathEscape(node), url.PathEscape(upid)), nil, "task log", &rows); err != nil {
		return nil, err
	}

	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, row.T)
	}

	return lines, nil
}

// UsedVMIDs lists every qemu and lxc id reported by the cluster.
func (p Proxmox) UsedVMIDs(ctx context.Context) ([]int, error) {
	var rows []proxmoxResourceRow
	if err := p.rest().read(ctx, http.MethodGet, proxmoxClusterResourcesPath, url.Values{proxmoxResourceTypeParam: {"vm"}}, "used vmids", &rows); err != nil {
		return nil, err
	}

	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.VMID)
	}

	return ids, nil
}
