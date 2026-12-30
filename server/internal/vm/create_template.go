package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/policy"
)

// auditVMCreate is the audit action recorded for a VM made from a template.
const auditVMCreate = "vm_create"

// Template clones must stay on the source node.
func createFromTemplate(ctx context.Context, policyService *policy.Policy, deps CreateDeps, clusterName string, actor auth.Identity, req CreateRequest, leaseDays int) (CreateResult, error) {
	tmpl, err := resolveTemplate(ctx, deps.Store, clusterName, req.TemplateID)
	if err != nil {
		return CreateResult{}, err
	}

	tmpl, live, err := refreshTemplateFromDiscovery(ctx, deps, clusterName, tmpl)
	if err != nil {
		return CreateResult{}, err
	}

	// The clone stays on the template's node. Override any client
	// supplied node - the selector is hidden in the UI, but a forged request
	// must not place the clone on a different node.
	req.Node = tmpl.Node

	// A zero disk size means "use the template's size" - the clone
	// keeps the template's disk as-is, no resize needed. Default it before
	// planCreate so checkTechnicalRange (MinDiskGB=1) does not reject a
	// zero, and so that no resize is planned.
	if req.Disk.SizeGB == 0 {
		req.Disk.SizeGB = tmpl.DiskSizeGB
	}

	if err := resolveTemplateBootBus(&req, tmpl); err != nil {
		return CreateResult{}, err
	}

	// Simple-mode template requests omit cpuCores/memoryMB - the clone
	// inherits the template's hardware. Default the zeros to the minimums
	// so checkTechnicalRange passes, and track that no override was
	// requested so that no hardware change is planned (it would shrink the
	// clone to 1 vCPU / 128 MB).
	hardwareOverride := defaultTemplateHardware(&req)

	plan, err := planCreate(ctx, policyService, deps, clusterName, req, templateInheritedDiskLayout(tmpl, live))
	if err != nil {
		return CreateResult{}, err
	}

	login, err := checkTemplateClone(ctx, policyService, clusterName, req, plan, hardwareOverride, tmpl, live)
	if err != nil {
		return CreateResult{}, err
	}

	private, err := templatePrivateNetwork(ctx, deps, clusterName, actor.Pool, req.PrivateNetwork, live)
	if err != nil {
		return CreateResult{}, err
	}

	cpu, ram := templateResources(plan, live, hardwareOverride)

	free, err := policyService.ReserveResources(ctx, clusterName, actor.Pool, req.Name, 0, cpu, ram, false)
	if err != nil {
		return CreateResult{}, err
	}

	lease, err := leaseTemplateAddress(ctx, deps, clusterName, live)
	if err != nil {
		free()
		return CreateResult{}, err
	}

	remaining := ClonePlan{
		Private: private,
		Node:    tmpl.Node, Pool: actor.Pool, LeaseDays: leaseDays, Tags: buildTags(req), Address: lease.plan(),
		InheritedDisks: tmpl.DiskCount, Start: req.StartAfterCreate, VCPUs: cpu, MemoryMB: ram,
	}

	if hardwareOverride {
		remaining.Hardware = &HardwarePlan{Sockets: plan.sockets, Cores: plan.cpuCores, MemoryMB: plan.memoryMB}
	}

	// Proxmox does not reduce disks.
	if plan.diskGB > tmpl.DiskSizeGB {
		remaining.ResizeDisk, remaining.ResizeGB = primaryDiskKey(tmpl.DiskBus), plan.diskGB
	}

	for _, extra := range plan.extraDisks {
		remaining.ExtraDisks = append(remaining.ExtraDisks, ExtraDisk{Bus: extra.bus, Storage: extra.storage, SizeGB: extra.sizeGB})
	}

	var password string

	remaining.Login, password = loginPlan(login)

	result, err := runClone(ctx, deps, cloneOrder{
		cluster: clusterName, actor: actor, action: auditVMCreate, plan: remaining, password: password,
		spec: buildCloneSpec(tmpl, live, plan, req, 0, actor.Pool),
	})

	return settleResources(policyService, actor.Pool, free, result, err)
}

// checkTemplateClone runs the last gates before a VMID is spent and returns
// the validated cloud-init login (nil when none was requested).
func checkTemplateClone(ctx context.Context, policyService *policy.Policy, clusterName string, req CreateRequest, plan createPlan, hardwareOverride bool, tmpl catalog.Template, live cluster.TemplateVM) (*cluster.CloudInitLogin, error) {
	// Run after planCreate so the check sees the resolved disk size: a forged
	// request carrying both a profileId (whose DiskGB may be smaller than the
	// template's) and a templateId would otherwise bypass this guard. The
	// plan's diskGB is also what decides the resize.
	if err := checkDiskReduction(plan.diskGB, tmpl); err != nil {
		return nil, err
	}

	// Without an override the clone inherits the template's live hardware and
	// NICs, so the same gates an own-VM clone passes apply to it.
	if err := checkInheritedTemplate(ctx, policyService, clusterName, hardwareOverride, live); err != nil {
		return nil, err
	}

	return resolveCloudInitLogin(req.CloudInit, live)
}

// refreshTemplateFromDiscovery is the clone-time freshness backstop. The stored row is the
// approval; discovery is the truth about
// the template's current values. Re-check before a VMID is spent: a template
// deleted since approval fails fast (ErrNotApproved) instead of failing
// after a VMID is consumed.
//
// It also returns the live discovery row (zero when discovery is skipped or
// unavailable); the clone gates read its hardware and NICs.
func refreshTemplateFromDiscovery(ctx context.Context, deps CreateDeps, clusterName string, tmpl catalog.Template) (catalog.Template, cluster.TemplateVM, error) {
	if deps.Templates == nil {
		return tmpl, cluster.TemplateVM{}, nil
	}

	live, err := deps.Templates.TemplateByVMID(ctx, tmpl.VMID)
	switch {
	case errors.Is(err, cluster.ErrNotFound):
		return catalog.Template{}, cluster.TemplateVM{}, fmt.Errorf("%w: template no longer exists", ErrNotApproved)
	case err != nil:
		// Discovery is unavailable - the approval still stands; the clone
		// itself will fail if the cluster is truly unreachable.
		deps.Log.WarnContext(ctx, "template freshness check failed, proceeding with stored values", "component", "vm", "cluster", clusterName, "vmid", tmpl.VMID, "error", err)

		return tmpl, cluster.TemplateVM{}, nil
	case live.DiskUnreadable:
		// Keep the discovered node; the stored disk fields were validated at
		// approval and are never empty. The live hardware is unknown.
		deps.Log.WarnContext(ctx, "template disk unreadable at clone time, using stored disk fields", "component", "vm", "cluster", clusterName, "vmid", tmpl.VMID)

		tmpl.Node = live.Node

		return tmpl, live, nil
	default:
		tmpl.Node = live.Node
		tmpl.Name = live.Name
		tmpl.DiskStorage = live.DiskStorage
		tmpl.DiskSizeGB = live.DiskSizeGB
		tmpl.DiskBus = live.DiskBus

		if live.DiskCount > 0 {
			tmpl.DiskCount = live.DiskCount
		}

		return tmpl, live, nil
	}
}

// resolveTemplateBootBus pins the request's boot bus to the template's.
// Proxmox clone has no bus parameter, so accepting a different value would
// falsely imply the server could honor it. The matching value is filled in so
// bus-slot validation counts the boot disk on the right bus.
func resolveTemplateBootBus(req *CreateRequest, tmpl catalog.Template) error {
	bus := tmpl.DiskBus
	if bus == "" {
		bus = defaultDiskBus
	}

	if req.Disk.Bus != "" && req.Disk.Bus != bus {
		return fmt.Errorf("%w: template boot disk bus is %q, not %q", ErrInvalidRequest, bus, req.Disk.Bus)
	}

	req.Disk.Bus = bus

	return nil
}

// templateDiskBusCounts counts the template's data disks per bus.
func templateDiskBusCounts(disks []cluster.Disk) map[string]int {
	counts := make(map[string]int, len(maxDisksForBus))
	for _, disk := range disks {
		counts[string(disk.Bus)]++
	}

	return counts
}

// templateInheritedDiskLayout converts the best available template facts into
// the disk footprint planCreate must add to the requested extras. Live
// discovery is authoritative; the approval row's disk_count is the fallback.
func templateInheritedDiskLayout(tmpl catalog.Template, live cluster.TemplateVM) inheritedDiskLayout {
	count := tmpl.DiskCount
	if templateLiveKnown(live) && live.DiskCount > 0 {
		count = live.DiskCount
	}

	layout := inheritedDiskLayout{count: count, distributionUnknown: true}
	if !templateLiveKnown(live) {
		// shortcut: catalog_templates stores no total bytes, so a discovery-down
		// size check sees only the primary disk; add disk_total_gb if that
		// fallback must become exact.
		return layout
	}

	if len(live.Disks) == live.DiskCount && live.DiskCount > 0 {
		layout.busCounts = templateDiskBusCounts(live.Disks)
		layout.distributionUnknown = false
	}

	totalGB := int((live.DiskTotal + cluster.GiB - 1) / cluster.GiB)
	if totalGB > tmpl.DiskSizeGB {
		layout.additionalGB = totalGB - tmpl.DiskSizeGB
	}

	return layout
}

// checkInheritedTemplate runs the template gates when discovery returned the
// template's config. The isolation VLAN always applies: the clone's NICs come
// from the template whether or not hardware is overridden. The gabarit and
// node-capacity gates apply only when the clone inherits the template's
// hardware (no override); an overridden request is checked by planCreate.
func checkInheritedTemplate(ctx context.Context, policyService *policy.Policy, clusterName string, hardwareOverride bool, live cluster.TemplateVM) error {
	if !templateLiveKnown(live) {
		return nil
	}

	gabarit, err := policyService.Gabarit(ctx, clusterName)
	if err != nil {
		return fmt.Errorf("read vmid range: %w", err)
	}

	source := Entity{
		Node:              live.Node,
		Sockets:           live.Sockets,
		Cores:             live.Cores,
		MemoryTotal:       live.MemoryTotal,
		DiskTotal:         live.DiskTotal,
		NetworkInterfaces: live.NetworkInterfaces,
	}

	if err := checkCloneVLAN(gabarit.IsolationVLANTag, source); err != nil {
		return err
	}

	if hardwareOverride {
		return nil
	}

	if err := checkCloneGabarit(ctx, policyService, clusterName, source, live.DiskCount); err != nil {
		return err
	}

	return checkCloneCapacity(ctx, policyService, clusterName, source)
}

// templateLiveKnown reports whether discovery returned the template's config,
// so its hardware and NICs are real and the clone gates can run on them.
// shortcut: when discovery is unavailable or the config is unreadable the
// gates are skipped and the clone proceeds on stored values; upgrade by
// refusing the clone when the live config cannot be read.
func templateLiveKnown(live cluster.TemplateVM) bool {
	return live.VMID != 0 && !live.DiskUnreadable
}

func templateResources(plan createPlan, live cluster.TemplateVM, hardwareOverride bool) (int, int) {
	if hardwareOverride {
		return plan.sockets * plan.cpuCores, plan.memoryMB
	}

	return live.Sockets * live.Cores, int(live.MemoryTotal / cluster.MiB)
}
