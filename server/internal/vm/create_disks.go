package vm

import (
	"context"
	"fmt"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
)

// diskPlan is one resolved and validated extra disk (the boot disk lives in
// createPlan's storage/diskGB/bus fields).
type diskPlan struct {
	bus     string
	storage string
	sizeGB  int
}

// resolveDiskLayout returns the boot disk bus and the extra disks of a create
// request. A profile or a template already resolves the disk, so a request
// bus or extra disks beside either is rejected rather than silently merged.
// A Windows install moves every disk to SATA (installDiskBus).
func resolveDiskLayout(req CreateRequest, bus string) (string, []diskPlan, error) {
	resolved := req.ProfileID != "" || req.TemplateID != 0
	if resolved && (req.Disk.Bus != "" || len(req.Disks) > 0) {
		return "", nil, fmt.Errorf("%w: disk bus and extra disks are not allowed with a profile or template", ErrInvalidRequest)
	}

	if req.Disk.Bus != "" {
		if _, ok := maxDisksForBus[cluster.DiskBus(req.Disk.Bus)]; !ok {
			return "", nil, fmt.Errorf("%w: disk bus %q", ErrInvalidRequest, req.Disk.Bus)
		}

		bus = req.Disk.Bus
	}

	bus = installDiskBus(req, bus)
	used := map[string]int{bus: 1}
	extras := make([]diskPlan, 0, len(req.Disks))

	for _, disk := range req.Disks {
		if _, ok := maxDisksForBus[cluster.DiskBus(disk.Bus)]; !ok {
			return "", nil, fmt.Errorf("%w: disk bus %q", ErrInvalidRequest, disk.Bus)
		}

		if disk.Storage == "" {
			return "", nil, fmt.Errorf("%w: every extra disk needs a storage", ErrInvalidRequest)
		}

		if disk.SizeGB < MinDiskGB || disk.SizeGB > MaxDiskGB {
			return "", nil, fmt.Errorf("%w: disk sizeGB must be between %d and %d", ErrOutOfRange, MinDiskGB, MaxDiskGB)
		}

		extra := diskPlan{bus: installDiskBus(req, disk.Bus), storage: disk.Storage, sizeGB: disk.SizeGB}
		used[extra.bus]++

		if used[extra.bus] > maxDisksForBus[cluster.DiskBus(extra.bus)] {
			return "", nil, fmt.Errorf("%w: %s", ErrBusFull, extra.bus)
		}

		extras = append(extras, extra)
	}

	return bus, extras, nil
}

// checkExtraDiskStorages rejects an extra disk on a storage the catalog does
// not approve on the placed node.
func checkExtraDiskStorages(resources catalog.Resources, node string, extras []diskPlan) error {
	for _, extra := range extras {
		if !resources.HasStorage(extra.storage, node) {
			return fmt.Errorf("%w: storage %q on node %q", ErrNotApproved, extra.storage, node)
		}
	}

	return nil
}

// layoutDisks returns every disk of the plan, boot disk first, as cluster
// disks so the per-storage free-space check can group them.
func layoutDisks(storage string, diskGB int, extras []diskPlan) []cluster.Disk {
	disks := []cluster.Disk{{Storage: storage, SizeGB: diskGB}}
	for _, extra := range extras {
		disks = append(disks, cluster.Disk{Storage: extra.storage, SizeGB: extra.sizeGB})
	}

	return disks
}

// totalDiskSize sums the boot disk and the extras, the figure the gabarit,
// node capacity and placement compare.
func totalDiskSize(diskGB int, extras []diskPlan) int {
	for _, extra := range extras {
		diskGB += extra.sizeGB
	}

	return diskGB
}

// checkLayoutDiskSpace checks live free space per storage for the whole
// layout (each storage against the sum of the disks it receives).
func checkLayoutDiskSpace(ctx context.Context, freeSpace FreeSpaceChecker, node, storage string, diskGB int, extras []diskPlan) error {
	return checkCloneDiskSpace(ctx, freeSpace, node, layoutDisks(storage, diskGB, extras))
}
