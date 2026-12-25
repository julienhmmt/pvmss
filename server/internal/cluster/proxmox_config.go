package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// proxmoxVMConfig is a loosely decoded VM config because Proxmox mixes numeric and string value types.
type proxmoxVMConfig map[string]any

func (c proxmoxVMConfig) str(key string) string {
	v, ok := c[key]
	if !ok {
		return ""
	}

	if s, ok := v.(string); ok {
		return s
	}

	return fmt.Sprintf("%v", v)
}

func (c proxmoxVMConfig) int(key string) int {
	v, ok := c[key]
	if !ok {
		return 0
	}

	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(t)
		return n
	default:
		return 0
	}
}

// fetchVMConfig reads a VM's full configuration.
func fetchVMConfig(ctx context.Context, rest proxmoxRESTClient, node string, vmid int) (proxmoxVMConfig, error) {
	raw, err := rest.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid), nil)
	if err != nil {
		return nil, err
	}

	var cfg proxmoxVMConfig
	if err := decodeData(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode vm config: %w", err)
	}

	return cfg, nil
}

// proxmoxBusRange mirrors the write-side slot limits in vm/disks.go.
// The tables cannot share code without an import cycle; keep them in sync with Proxmox limits.
var proxmoxBusRange = map[DiskBus]int{
	DiskBusVirtio: 15,
	DiskBusSCSI:   30,
	DiskBusSATA:   5,
	DiskBusIDE:    3,
}

// cdromDiskKey is the fixed slot PVMSS always uses for the CD-ROM drive
// (client.go: "CDROMState describes the fixed ide2 CD-ROM drive").
const cdromDiskKey = "ide2"

// diskKeySCSI0 is the first SCSI disk slot, used in fixtures and assertions.
const diskKeySCSI0 = "scsi0"

// scsiController must be virtio-scsi-single: Proxmox ignores iothread with virtio-scsi-pci,
// while single gives each disk its own controller and dedicated iothread.
const scsiController = "virtio-scsi-single"

const cdromMountedValue = "local:iso/debian-12.iso,media=cdrom"

// cloudInitDiskKey is fixed at ide3 so cloud-init never overwrites the ide2 CD-ROM slot.
// The IDE disk allocator stays below this slot to keep it reserved.
const cloudInitDiskKey = "ide3"

// proxmoxEmptyVolume is Proxmox's sentinel for an empty or detached drive slot.
const proxmoxEmptyVolume = "none"

// cfgHasSerial reports whether any serialN entry exists.
func cfgHasSerial(cfg proxmoxVMConfig) bool {
	for index := range 4 {
		if _, ok := cfg[fmt.Sprintf("serial%d", index)].(string); ok {
			return true
		}
	}

	return false
}

// parseDisks reads data disks in bus/index order because callers expect a stable listing.
func parseDisks(cfg proxmoxVMConfig) ([]Disk, int64) {
	var disks []Disk

	var total int64

	for _, bus := range []DiskBus{DiskBusVirtio, DiskBusSCSI, DiskBusSATA, DiskBusIDE} {
		for index := 0; index <= proxmoxBusRange[bus]; index++ {
			key := fmt.Sprintf("%s%d", bus, index)
			if key == cdromDiskKey || key == cloudInitDiskKey {
				continue
			}

			value, ok := cfg[key].(string)
			if !ok || value == "" || value == proxmoxEmptyVolume || isCloudInitVolume(value) {
				continue
			}

			storage, sizeGB, format := parseDiskValue(value)
			if storage == "" {
				continue
			}

			disks = append(disks, Disk{Key: key, Bus: bus, BusIndex: index, Storage: storage, SizeGB: sizeGB, Format: format})
			total += int64(sizeGB) * 1024 * 1024 * 1024
		}
	}

	return disks, total
}

// parseDiskValue splits a Proxmox disk value into storage, whole-GB size, and image format.
func parseDiskValue(value string) (storage string, sizeGB int, format string) {
	volume, options, _ := strings.Cut(value, ",")

	storage, _, ok := strings.Cut(volume, ":")
	if !ok {
		return "", 0, ""
	}

	for opt := range strings.SplitSeq(options, ",") {
		key, val, ok := strings.Cut(opt, "=")
		if !ok {
			continue
		}

		switch key {
		case "size":
			sizeGB = parseProxmoxSizeGB(val)
		case "format":
			format = val
		}
	}

	if format == "" {
		format = parseDiskFormatFromVolume(volume)
	}

	return storage, sizeGB, format
}

// parseDiskFormatFromVolume infers format from file-backed volume suffixes; block volumes leave it empty.
func parseDiskFormatFromVolume(volume string) string {
	_, filePart, ok := strings.Cut(volume, ":")
	if !ok {
		filePart = volume
	}

	dot := strings.LastIndexByte(filePart, '.')
	if dot < 0 || dot == len(filePart)-1 {
		return ""
	}

	return filePart[dot+1:]
}

// parseProxmoxSizeGB converts unit-suffixed or bare-byte Proxmox sizes to whole GB.
func parseProxmoxSizeGB(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}

	unit := raw[len(raw)-1]

	var multiplier float64

	var numPart string

	switch unit {
	case 'T', 't':
		multiplier, numPart = 1024, raw[:len(raw)-1]
	case 'G', 'g':
		multiplier, numPart = 1, raw[:len(raw)-1]
	case 'M', 'm':
		multiplier, numPart = 1.0/1024, raw[:len(raw)-1]
	case 'K', 'k':
		multiplier, numPart = 1.0/(1024*1024), raw[:len(raw)-1]
	default:
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			return int(n / (1024 * 1024 * 1024))
		}

		return 0
	}

	n, err := strconv.ParseFloat(numPart, 64)
	if err != nil {
		return 0
	}

	return int(n * multiplier)
}

// occupiedByNonISO reports a non-ISO volume in the CD-ROM slot, usually a cloned cloud-init drive.
func occupiedByNonISO(cfg proxmoxVMConfig) bool {
	value, _ := cfg[cdromDiskKey].(string)
	volume, _, _ := strings.Cut(value, ",")

	return volume != "" && volume != proxmoxEmptyVolume && !strings.Contains(volume, ":iso/")
}

// parseCDROM reads the fixed ide2 slot's state.
func parseCDROM(cfg proxmoxVMConfig) CDROMState {
	value, ok := cfg[cdromDiskKey].(string)
	if !ok || value == "" {
		return CDROMState{State: CDROMAbsent}
	}

	volume, _, _ := strings.Cut(value, ",")
	if volume == "" || volume == proxmoxEmptyVolume {
		return CDROMState{State: CDROMEmpty}
	}

	// Proxmox parks the cloud-init drive on ide2 by default (a template clone
	// keeps it). Only "storage:iso/file" volumes are ISOs.
	if !strings.Contains(volume, ":iso/") {
		return CDROMState{State: CDROMOccupied}
	}

	return CDROMState{State: CDROMMounted, ISOVolID: volume}
}

// proxmoxNICModels are the network card models Proxmox accepts as the
// key-less first segment of a netN value.
var proxmoxNICModels = map[string]bool{
	string(DiskBusVirtio): true, "e1000": true, "e1000e": true, "rtl8139": true, "vmxnet3": true,
}

// parseNetworkInterfaces reads Proxmox's net0..net31 entries.
// IPAddresses stay empty because live agent reads are deferred to GuestNetworkReader.
func parseNetworkInterfaces(cfg proxmoxVMConfig) []NetworkInterface {
	var nics []NetworkInterface

	fixed := addressEditable(cfg)

	for index := range NetworkSlots {
		value, ok := cfg[fmt.Sprintf("net%d", index)].(string)
		if !ok || value == "" {
			continue
		}

		nic := parseNetValue(index, value)
		if fixed {
			nic.StaticIP = staticIPv4(cfg.str(fmt.Sprintf("ipconfig%d", index)))
		}

		nics = append(nics, nic)
	}

	return nics
}

func parseNetValue(index int, value string) NetworkInterface {
	nic := NetworkInterface{Index: index}

	for opt := range strings.SplitSeq(value, ",") {
		key, val, hasEquals := strings.Cut(opt, "=")

		switch {
		case !hasEquals:
			// A bare model with no MAC ("virtio" alone, auto-assigned by Proxmox).
			if proxmoxNICModels[key] {
				nic.Model = key
			}
		case key == netKeyBridge:
			nic.Bridge = val
		case key == "tag":
			if n, err := strconv.Atoi(val); err == nil {
				nic.VLAN = &n
			}
		case key == "rate":
			if n, err := strconv.ParseFloat(val, 64); err == nil {
				r := int(n)
				nic.RateMbps = &r
			}
		case key == "firewall":
			nic.Firewall = val == "1"
		case key == "mtu":
			if n, err := strconv.Atoi(val); err == nil {
				nic.MTU = n
			}
		case proxmoxNICModels[key]:
			nic.Model = key
			nic.MAC = val
		}
	}

	return nic
}

// parseBootOrder reads only the modern order= form; legacy bootdisk syntax is outside the supported scope.
func parseBootOrder(cfg proxmoxVMConfig) []string {
	raw := cfg.str("boot")

	_, order, ok := strings.Cut(raw, "order=")
	if !ok {
		return nil
	}

	var result []string

	for entry := range strings.SplitSeq(order, ";") {
		if entry = strings.TrimSpace(entry); entry != "" {
			result = append(result, entry)
		}
	}

	return result
}

// splitProxmoxTags splits Proxmox's semicolon-joined tag string.
func splitProxmoxTags(raw string) []string {
	if raw == "" {
		return nil
	}

	var result []string

	for tag := range strings.SplitSeq(raw, ";") {
		if tag = strings.TrimSpace(tag); tag != "" {
			result = append(result, tag)
		}
	}

	return result
}

// hydrateVM fills config-level fields missing from /cluster/resources; hydrateVMs bounds its concurrency.
func hydrateVM(ctx context.Context, rest proxmoxRESTClient, vm *VM) error {
	cfg, err := fetchVMConfig(ctx, rest, vm.Node, vm.VMID)
	if err != nil {
		return err
	}

	vm.Sockets = cfg.int("sockets")
	if vm.Sockets == 0 {
		vm.Sockets = 1
	}

	vm.Cores = cfg.int("cores")
	if vm.Cores == 0 {
		vm.Cores = 1
	}

	vm.Disks, vm.DiskTotal = parseDisks(cfg)
	vm.CDROM = parseCDROM(cfg)
	vm.NetworkInterfaces = parseNetworkInterfaces(cfg)
	vm.BootOrder = parseBootOrder(cfg)
	vm.Description = cfg.str("description")
	vm.HasSerial = cfgHasSerial(cfg)
	vm.Agent = agentEnabled(cfg.str("agent"))
	vm.OSType = cfg.str("ostype")

	applyConfigSummary(vm, cfg)

	return nil
}

// bytesPerMiBConfig converts the MiB unit of the config "memory" key to bytes.
const bytesPerMiBConfig int64 = 1024 * 1024

// applyConfigSummary makes config authoritative for fields whose resource-row values lag writes.
// Name and memory keep the summary value when config omits them.
// ponytail: tags always follow config because Proxmox omits the key when no tag is set.
func applyConfigSummary(vm *VM, cfg proxmoxVMConfig) {
	if name := cfg.str("name"); name != "" {
		vm.Name = name
	}

	vm.CPUCores = vm.Sockets * vm.Cores

	if mb := cfg.int("memory"); mb > 0 {
		vm.MemoryTotal = int64(mb) * bytesPerMiBConfig
	}

	vm.Tags = splitProxmoxTags(cfg.str("tags"))
}

// VMStatus reads live power state, lock, and uptime in one status/current call (ADR 0001).
func (p Proxmox) VMStatus(ctx context.Context, node string, vmid int) (VMLiveStatus, error) {
	raw, err := p.rest().do(ctx, http.MethodGet,
		fmt.Sprintf("/nodes/%s/qemu/%d/status/current", url.PathEscape(node), vmid), nil)
	if err != nil {
		return VMLiveStatus{}, err
	}

	var status struct {
		Status    string `json:"status"`
		QMPStatus string `json:"qmpstatus"`
		Lock      string `json:"lock"`
		Uptime    int64  `json:"uptime"`
	}
	if err := decodeData(raw, &status); err != nil {
		return VMLiveStatus{}, fmt.Errorf("decode vm status: %w", err)
	}

	return VMLiveStatus{
		Status: parseVMStatus(status.Status, status.QMPStatus),
		Lock:   status.Lock,
		Uptime: time.Duration(status.Uptime) * time.Second,
	}, nil
}

// parseVMStatus lets qmpstatus win because paused guests still report status=running.
// Unknown values degrade to stopped, matching the snapshot path's best-effort posture.
func parseVMStatus(s, qmpStatus string) VMStatus {
	if s == string(VMRunning) && (qmpStatus == "paused" || qmpStatus == "suspended") {
		return VMPaused
	}

	switch VMStatus(s) {
	case VMRunning, VMStopped, VMPaused:
		return VMStatus(s)
	default:
		return VMStopped
	}
}

// encodeNetValue renders a NetworkInterface back to Proxmox's netN grammar.
func encodeNetValue(iface NetworkInterface) string {
	model := iface.Model
	if model == "" {
		model = "virtio"
	}

	parts := []string{model}
	if iface.MAC != "" {
		parts[0] = model + "=" + iface.MAC
	}

	if iface.Bridge != "" {
		parts = append(parts, "bridge="+iface.Bridge)
	}

	if iface.VLAN != nil {
		parts = append(parts, fmt.Sprintf("tag=%d", *iface.VLAN))
	}

	if iface.RateMbps != nil {
		parts = append(parts, fmt.Sprintf("rate=%d", *iface.RateMbps))
	}

	// The per-VM firewall is always armed as the base isolation layer.
	parts = append(parts, "firewall=1")

	if iface.MTU > 0 {
		parts = append(parts, fmt.Sprintf("mtu=%d", iface.MTU))
	}

	return strings.Join(parts, ",")
}
