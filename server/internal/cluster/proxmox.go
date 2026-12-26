package cluster

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
	"sync"
	"time"
)

// Proxmox is the real Proxmox VE REST implementation (https://pve.proxmox.com/pve-docs/api-viewer/).
// Writes use the service API token, which is CSRF-exempt; Authenticate and ChangePassword mint end-user tickets instead.
type Proxmox struct {
	BaseURL               string
	APITokenName          string
	APITokenValue         string
	TLSInsecureSkipVerify bool
	// TLS is the per-cluster CA / pin / client-certificate material.
	TLS store.ClusterTLS
	// httpClient reuses one Transport connection pool; rest lazily initializes it for zero-value test clients.
	httpClient *http.Client
	// log and name feed the REST client's per-call Debug line.
	log  *slog.Logger
	name string
}

// LogValue keeps the API token out of logs when a Proxmox value is logged.
func (Proxmox) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// proxmoxResourceRow is one row of Proxmox's combined /cluster/resources response.
type proxmoxResourceRow struct {
	Type       string  `json:"type"` // "node", "qemu", "storage", ...
	Node       string  `json:"node"`
	Status     string  `json:"status"`
	VMID       int     `json:"vmid"`
	Name       string  `json:"name"`
	Pool       string  `json:"pool"`
	Tags       string  `json:"tags"`
	MaxCPU     float64 `json:"maxcpu"`
	CPU        float64 `json:"cpu"`
	MaxMem     int64   `json:"maxmem"`
	Mem        int64   `json:"mem"`
	MaxDisk    int64   `json:"maxdisk"`
	Disk       int64   `json:"disk"`
	Storage    string  `json:"storage"`
	PluginType string  `json:"plugintype"`
	Content    string  `json:"content"`
	Shared     int     `json:"shared"`   // 1 when storage.cfg marks the storage shared
	Template   int     `json:"template"` // 1 when the qemu VM is a template
	Uptime     int64   `json:"uptime"`   // seconds, for node and qemu rows
}

// StorageSnapshotCapability reports snapshot support for a storage plugin and disk format.
// Block-backed plugins snapshot natively; file-backed plugins need qcow2.
func StorageSnapshotCapability(pluginType, format string) (canSnapshot, canVMState bool) {
	switch pluginType {
	case "zfspool", "lvmthin", "rbd", "btrfs":
		return true, true
	case "dir", pluginNFS, "cifs", "cephfs":
		return format == "qcow2", format == "qcow2"
	default:
		return false, false
	}
}

// pluginSupportsVMState reports plugins that snapshot RAM state natively; disk format is decided separately.
func pluginSupportsVMState(pluginType string) bool {
	switch pluginType {
	case "zfspool", "lvmthin", "rbd", "btrfs":
		return true
	default:
		return false
	}
}

// proxmoxClusterResourcesPath is the /cluster/resources endpoint, used by
// Snapshot, ListStorages and ListTemplates.
const proxmoxClusterResourcesPath = "/cluster/resources"

// proxmoxResourceTypeParam filters /cluster/resources by row type.
const proxmoxResourceTypeParam = "type"

// proxmoxStorageType is the /cluster/resources type of a storage row.
const proxmoxStorageType = "storage"

// Snapshot reads cluster resources, then hydrates each VM config omitted by the summary.
func (p Proxmox) Snapshot(ctx context.Context) (Snapshot, error) {
	return p.SnapshotFrom(ctx, Snapshot{})
}

// SnapshotFrom reuses prior VM hydration for unchanged resource rows and refreshes only changed VMs.
// External config edits invisible in the resource row wait for the next full Snapshot; PVMSS writes trigger one.
func (p Proxmox) SnapshotFrom(ctx context.Context, prev Snapshot) (Snapshot, error) {
	rest := p.rest()

	snap, err := proxmoxResources(ctx, rest)
	if err != nil {
		return Snapshot{}, err
	}

	snap.ProxmoxVersion = prev.ProxmoxVersion
	if snap.ProxmoxVersion == "" {
		if snap.ProxmoxVersion, err = proxmoxVersion(ctx, rest); err != nil {
			return Snapshot{}, err
		}
	}

	vms, err := hydrateChangedVMs(ctx, rest, snap, prev.VMs)
	if err != nil {
		return Snapshot{}, err
	}

	snap.VMs = vms

	return snap, nil
}

// hydrateChangedVMs reuses unchanged hydration, preserves order, and drops VMs gone before their config read.
// VMs on an offline node keep their last known config, so one node down does not fail the whole cluster.
func hydrateChangedVMs(ctx context.Context, rest proxmoxRESTClient, snap Snapshot, prev []VM) ([]VM, error) {
	vms := snap.VMs

	offline := make(map[string]bool)
	for _, node := range snap.Nodes {
		offline[node.Name] = node.Status == NodeOffline
	}

	prevByID := make(map[int]VM, len(prev))
	for _, vm := range prev {
		prevByID[vm.VMID] = vm
	}

	reused := make([]bool, len(vms))

	var stale []VM

	for i, vm := range vms {
		old, ok := prevByID[vm.VMID]
		if offline[vm.Node] {
			vms[i], reused[i] = withoutConfigRead(vm, old), true

			continue
		}

		if !ok || old.ResourceDigest != vm.ResourceDigest {
			stale = append(stale, vm)

			continue
		}

		old.Uptime, old.CPUUsage, old.MemoryUsed = vm.Uptime, vm.CPUUsage, vm.MemoryUsed
		vms[i], reused[i] = old, true
	}

	hydrated, err := hydrateVMs(ctx, rest, stale)
	if err != nil {
		return nil, err
	}

	fresh := make(map[int]VM, len(hydrated))
	for _, vm := range hydrated {
		fresh[vm.VMID] = vm
	}

	out := make([]VM, 0, len(vms))

	for i, vm := range vms {
		if reused[i] {
			out = append(out, vm)
		} else if h, ok := fresh[vm.VMID]; ok {
			if h.ResourceDigest == "" {
				h = withoutConfigRead(h, prevByID[vm.VMID])
			}

			out = append(out, h)
		}
	}

	return out, nil
}

// withoutConfigRead merges a resources row with the config of the previous snapshot, if any.
// The empty digest makes the next refresh read the config again.
func withoutConfigRead(row, old VM) VM {
	if old.VMID == row.VMID {
		old.Node, old.Status, old.Pool = row.Node, row.Status, row.Pool
		old.Uptime, old.CPUUsage, old.MemoryUsed = row.Uptime, row.CPUUsage, row.MemoryUsed
		row = old
	}

	row.ResourceDigest = ""

	return row
}

// Topology reads cluster resources without VM hydration or the version read.
func (p Proxmox) Topology(ctx context.Context) (Snapshot, error) {
	return proxmoxResources(ctx, p.rest())
}

// proxmoxResources reads /cluster/resources into an unhydrated Snapshot.
func proxmoxResources(ctx context.Context, rest proxmoxRESTClient) (Snapshot, error) {
	raw, err := rest.do(ctx, http.MethodGet, proxmoxClusterResourcesPath, nil)
	if err != nil {
		return Snapshot{}, err
	}

	var rows []proxmoxResourceRow
	if err := decodeData(raw, &rows); err != nil {
		return Snapshot{}, fmt.Errorf("decode cluster resources: %w", err)
	}

	var snap Snapshot

	for _, row := range rows {
		switch row.Type {
		case "node":
			snap.Nodes = append(snap.Nodes, proxmoxNodeFromRow(row))
		case "qemu":
			snap.VMs = append(snap.VMs, proxmoxVMFromRow(row))
		case proxmoxStorageType:
			snap.Storages = append(snap.Storages, proxmoxStorageFromRow(row))
		}
	}

	return snap, nil
}

// hydrateConcurrency bounds the in-flight config/status reads of one snapshot.
const hydrateConcurrency = 8

// hydrateVMs bounds concurrent config reads, drops VMs that vanish, preserves order, and aborts on other failures.
// A VM whose node does not answer comes back with an empty ResourceDigest.
func hydrateVMs(ctx context.Context, rest proxmoxRESTClient, vms []VM) ([]VM, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		gone     = make([]bool, len(vms))
		sem      = make(chan struct{}, hydrateConcurrency)
	)

	for i := range vms {
		sem <- struct{}{}

		wg.Go(func() {
			defer func() { <-sem }()

			err := hydrateVM(ctx, rest, &vms[i])

			switch {
			case err == nil:
			case errors.Is(err, ErrNotFound):
				gone[i] = true

				logctx.From(ctx).DebugContext(ctx, "vm gone before hydration", "vmid", vms[i].VMID, "node", vms[i].Node)
			case isNodeUnavailable(err):
				// The node went down before the cluster noticed: the caller keeps the last known config.
				vms[i].ResourceDigest = ""
			default:
				mu.Lock()

				if firstErr == nil {
					firstErr = fmt.Errorf("hydrate vm %d: %w", vms[i].VMID, err)

					cancel()
				}

				mu.Unlock()
			}
		})
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	kept := make([]VM, 0, len(vms))

	for i := range vms {
		if !gone[i] {
			kept = append(kept, vms[i])
		}
	}

	return kept, nil
}

// DisplayName returns the cluster name, falling back to the first node hostname on standalone nodes.
func (p Proxmox) DisplayName(ctx context.Context) (string, error) {
	rest := p.rest()

	raw, err := rest.do(ctx, http.MethodGet, "/cluster/status", nil)
	if err != nil {
		return "", err
	}

	var rows []proxmoxClusterStatusRow
	if err := decodeData(raw, &rows); err != nil {
		return "", fmt.Errorf("decode cluster status: %w", err)
	}

	for _, row := range rows {
		if row.Type == "cluster" {
			return row.Name, nil
		}
	}

	for _, row := range rows {
		if row.Type == "node" && row.Name != "" {
			return row.Name, nil
		}
	}

	return "", nil
}

// proxmoxClusterStatusRow is one row of /cluster/status.
type proxmoxClusterStatusRow struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Online int    `json:"online"`
}

func proxmoxNodeFromRow(row proxmoxResourceRow) Node {
	status := NodeUnknown

	switch row.Status {
	case "online":
		status = NodeOnline
	case "offline":
		status = NodeOffline
	}

	return Node{
		Name:         row.Node,
		Status:       status,
		CPUCores:     int(row.MaxCPU),
		CPUUsage:     row.CPU,
		MemoryTotal:  row.MaxMem,
		MemoryUsed:   row.Mem,
		StorageTotal: row.MaxDisk,
		StorageUsed:  row.Disk,
	}
}

func proxmoxVMFromRow(row proxmoxResourceRow) VM {
	status := VMStopped

	switch row.Status {
	case string(VMRunning):
		status = VMRunning
	case "paused":
		status = VMPaused
	}

	return VM{
		VMID:        row.VMID,
		Name:        row.Name,
		Node:        row.Node,
		Status:      status,
		Pool:        row.Pool,
		Tags:        splitProxmoxTags(row.Tags),
		CPUCores:    int(row.MaxCPU),
		MemoryTotal: row.MaxMem,
		Uptime:      time.Duration(row.Uptime) * time.Second,
		CPUUsage:    row.CPU,
		MemoryUsed:  row.Mem,
		ResourceDigest: fmt.Sprintf("%s|%s|%s|%s|%s|%g|%d|%d|%d",
			row.Node, row.Status, row.Name, row.Tags, row.Pool, row.MaxCPU, row.MaxMem, row.MaxDisk, row.Template),
	}
}

func proxmoxStorageFromRow(row proxmoxResourceRow) Storage {
	return Storage{
		Name:            row.Storage,
		Node:            row.Node,
		Type:            row.PluginType,
		PluginType:      row.PluginType,
		Content:         row.Content,
		Total:           row.MaxDisk,
		Used:            row.Disk,
		SupportsVMState: pluginSupportsVMState(row.PluginType) && StorageAllowsVMState(row.Content),
		Shared:          row.Shared == 1,
	}
}

// proxmoxVersion reads the cluster's reported PVE version string.
func proxmoxVersion(ctx context.Context, rest proxmoxRESTClient) (string, error) {
	raw, err := rest.do(ctx, http.MethodGet, "/version", nil)
	if err != nil {
		return "", err
	}

	var v struct {
		Version string `json:"version"`
	}
	if err := decodeData(raw, &v); err != nil {
		return "", fmt.Errorf("decode version: %w", err)
	}

	return v.Version, nil
}
