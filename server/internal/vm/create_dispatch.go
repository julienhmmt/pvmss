package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"slices"
)

// dispatchCreateWithRetry dispatches a CreateVM call, retrying with a fresh
// VMID when Proxmox reports a collision (max 3 attempts).
// A retry with a new VMID is not a mutation replay - the original create never
// succeeded, so ProxMate's idempotency concern does not apply. Returns the
// final VMID (which may differ from spec.VMID after a retry) and the UPID.
func dispatchCreateWithRetry(ctx context.Context, deps CreateDeps, spec cluster.VMSpec) (int, string, error) {
	return retryWithFreshVMID(ctx, deps, spec.VMID, "create", func(vmid int) (string, error) {
		spec.VMID = vmid

		return deps.Creator.CreateVM(ctx, spec)
	})
}

// dispatchCloneWithRetry dispatches a CloneVM call with the same VMID collision
// retry as dispatchCreateWithRetry. Returns the final
// NewVMID (which may differ after a retry) and the UPID.
func dispatchCloneWithRetry(ctx context.Context, deps CreateDeps, spec cluster.CloneSpec) (int, string, error) {
	return retryWithFreshVMID(ctx, deps, spec.NewVMID, "clone", func(vmid int) (string, error) {
		spec.NewVMID = vmid

		return deps.Creator.CloneVM(ctx, spec)
	})
}

// retryWithFreshVMID is the shared VMID-collision retry loop. dispatch is called with the
// current VMID; on ErrVMIDTaken it allocates
// a fresh VMID and retries, up to maxVMIDRetries times. label is "create" or "clone" for the
// error message and log.
func retryWithFreshVMID(ctx context.Context, deps CreateDeps, initialVMID int, label string, dispatch func(vmid int) (string, error)) (int, string, error) {
	vmid := initialVMID

	for attempt := 0; ; attempt++ {
		upid, err := dispatch(vmid)
		if err == nil {
			return vmid, upid, nil
		}

		if !errors.Is(err, cluster.ErrVMIDTaken) || attempt >= maxVMIDRetries {
			return 0, "", fmt.Errorf("%w: %s: %w", ErrClusterCreate, label, err)
		}

		deps.Log.InfoContext(ctx, "vmid collision, retrying", "component", "vm", "vmid", vmid, "attempt", attempt+1)

		newVMID, err := allocateVMID(ctx, deps)
		if err != nil {
			return 0, "", fmt.Errorf("%w: allocate vmid on retry: %w", ErrClusterCreate, err)
		}

		vmid = newVMID
	}
}

// rollbackFailedCreate purges a half-made VM after a failed create or clone
// task. The cleanup is best-effort: a failure is logged and
// does not mask the original error. An audit entry is recorded so the orphan
// is traceable - ProxMate deliberately kept half-made VMs, but in a self-
// service portal an orphan consuming the user's quota is indefensible.
// The Writer interface is used (not Creator) because Delete is a Writer
// method; when no Writer is wired (unit tests without the live path), the
// rollback is skipped.
func rollbackFailedCreate(ctx context.Context, deps CreateDeps, actor auth.Identity, clusterName string, vmid int, node, reason string) {
	if deps.Writer == nil {
		return
	}

	if err := deps.Writer.Delete(ctx, node, vmid); err != nil {
		deps.Log.ErrorContext(ctx, "rollback: failed to purge half-made vm", "component", "vm", "cluster", clusterName, "vmid", vmid, "node", node, "reason", reason, "error", err)

		return
	}

	deps.Log.InfoContext(ctx, "rollback: purged half-made vm", "component", "vm", "cluster", clusterName, "vmid", vmid, "node", node, "reason", reason)

	if err := deps.Audit.RecordAction(ctx, actor.Username, clusterName, vmid, "vm_create_rollback"); err != nil {
		deps.Log.ErrorContext(ctx, auditLogMsg, "component", "vm", "cluster", clusterName, "vmid", vmid, "error", err)
	}
}

// defaultTemplateHardware defaults zero CPU/memory to the technical
// minimums so checkTechnicalRange passes, and returns whether the caller
// explicitly supplied hardware (so applyPostCloneConfig can skip the
// post-clone UpdateHardware that would otherwise shrink the clone).
func defaultTemplateHardware(req *CreateRequest) bool {
	override := req.ProfileID != "" || req.CPUCores != 0 || req.MemoryMB != 0
	if req.CPUCores == 0 {
		req.CPUCores = MinCPUCores
	}

	if req.MemoryMB == 0 {
		req.MemoryMB = MinMemoryMB
	}

	return override
}

// resolveTemplate looks up the approved Proxmox template before any VMID is
// allocated. Returns ErrNotApproved for an unknown or
// disabled template - same "never spend a VMID on a rejected request"
// discipline as ISO validation.
func resolveTemplate(ctx context.Context, st *store.Store, clusterName string, templateID int) (catalog.Template, error) {
	templates, err := catalog.Templates(ctx, st, clusterName)
	if err != nil {
		return catalog.Template{}, fmt.Errorf("read templates: %w", err)
	}

	tmpl, err := catalog.FindTemplate(templates, templateID)
	if err != nil {
		return catalog.Template{}, notApprovedError(err)
	}

	return tmpl, nil
}

// checkDiskReduction rejects a disk size smaller than the template's disk
// (Proxmox does not reduce disks). The caller passes the
// resolved disk size (from planCreate, which applies profile overrides), so
// a forged request carrying both a profileId and a templateId cannot bypass
// this guard with a profile whose DiskGB is smaller than the template's.
func checkDiskReduction(diskGB int, tmpl catalog.Template) error {
	if diskGB < tmpl.DiskSizeGB {
		return fmt.Errorf("%w: requested %d GB, template disk is %d GB", ErrDiskReduction, diskGB, tmpl.DiskSizeGB)
	}

	return nil
}

// buildCloneSpec assembles the CloneSpec from the resolved template, plan,
// request, and allocated VMID. Full clone when the template
// is cloud-init capable (lvmthin cannot linked-clone an imported disk), or
// when the target storage differs from the template's disk storage. Linked
// otherwise.
func buildCloneSpec(tmpl catalog.Template, live cluster.TemplateVM, plan createPlan, req CreateRequest, vmid int, pool string) cluster.CloneSpec {
	full := (templateLiveKnown(live) && live.CloudInitCapable) || (plan.storage != "" && plan.storage != tmpl.DiskStorage)

	spec := cluster.CloneSpec{
		SourceVMID:  tmpl.VMID,
		SourceNode:  tmpl.Node,
		NewVMID:     vmid,
		Name:        req.Name,
		Full:        full,
		Pool:        pool,
		DiskBus:     tmpl.DiskBus,
		SourceDisks: slices.Clone(live.Disks),
	}

	if full && plan.storage != "" && plan.storage != tmpl.DiskStorage {
		spec.Storage = plan.storage
	}

	return spec
}

// planDiskSpecs lists the plan's disks for the create form, boot disk first.
func planDiskSpecs(plan createPlan) []cluster.DiskSpec {
	disks := []cluster.DiskSpec{{Storage: plan.storage, SizeGB: plan.diskGB, Bus: plan.bus}}
	for _, extra := range plan.extraDisks {
		disks = append(disks, cluster.DiskSpec{Storage: extra.storage, SizeGB: extra.sizeGB, Bus: extra.bus})
	}

	return disks
}

// buildCreateSpec assembles the cluster.VMSpec from the validated plan,
// request, actor identity, and allocated VMID. The "pvmss" tag is always
// present. Image-mode VMs also carry "pvmss-image" so the console
// can default to the readable text tab.
func buildCreateSpec(actor auth.Identity, req CreateRequest, plan createPlan, vmid int) cluster.VMSpec {
	tags := append([]string(nil), req.Tags...)
	if !slices.Contains(tags, "pvmss") {
		tags = append(tags, "pvmss")
	}

	// Stamp the admin-imposed isolation VLAN on every NIC.
	// The tag comes from the per-cluster gabarit; tenants never choose
	// it. Firewall is always true (the Proxmox per-VM firewall is armed by default, not
	// user-exposed).
	nics := make([]cluster.NICSpec, 0, len(plan.nics))
	for _, nic := range plan.nics {
		spec := cluster.NICSpec{Bridge: nic.bridge, Model: nic.model, Firewall: true}

		if plan.isolationVLANTag > 0 {
			tag := plan.isolationVLANTag
			spec.VLAN = &tag
		}

		nics = append(nics, spec)
	}

	// UEFI maps to bios=ovmf; the cluster create path
	// forces machine=q35 and provisions efidisk0 (+ tpmstate0 when TPM).
	bios := ""
	if plan.uefi {
		bios = "ovmf"
	}

	spec := cluster.VMSpec{
		VMID:             vmid,
		Node:             plan.node,
		Name:             req.Name,
		OSType:           req.OSType,
		Pool:             actor.Pool,
		Tags:             tags,
		Sockets:          plan.sockets,
		CPUCores:         plan.cpuCores,
		MemoryMB:         plan.memoryMB,
		Disks:            planDiskSpecs(plan),
		Network:          cluster.NetworkSpec(nics),
		BIOS:             bios,
		TPM:              plan.tpm,
		StartAfterCreate: req.StartAfterCreate,
	}
	if req.ISO != nil {
		spec.ISO = &cluster.ISOSpec{Storage: req.ISO.Storage, File: req.ISO.File}
	}

	return spec
}

// postCloneConfig bundles the inputs to applyPostCloneConfig.
type postCloneConfig struct {
	Deps             CreateDeps
	Actor            auth.Identity
	ClusterName      string
	VMID             int
	Node             string
	Plan             createPlan
	Template         catalog.Template
	StartAfterCreate bool
	Tags             []string
	DiskKey          string
	// HardwareOverride is false when the request omitted cpuCores/memoryMB
	// (simple template mode). The clone inherits the template's hardware
	// and UpdateHardware is skipped.
	HardwareOverride bool
	// Login is the account to create on first boot; nil keeps the template's.
	Login *cluster.CloudInitLogin
	// Address is the fixed address reserved for the VM; nil keeps the template's
	// network options.
	Address *addressLease
}

// Post-clone warnings. The creation UI matches these texts to translate them, and
// reads leftStopped to know the power state (post-submit.ts, create.svelte.ts).
const (
	leftStopped         = "; the VM was left stopped"
	warnTagFailed       = "the pvmss tag could not be set" + leftStopped
	warnHardwareFailed  = "the hardware settings could not be applied"
	warnResizeFailed    = "the disk could not be resized"
	warnLoginFailed     = "the login could not be applied" + leftStopped
	warnAddressFailed   = "the network address could not be applied" + leftStopped
	warnStartFailed     = "the VM could not be started" + leftStopped
	warnExtraDiskFailed = "extra disk %d could not be added" + leftStopped
)

// applyPostCloneConfig runs hardware overrides, the network address, the
// cloud-init login, the boot resize, extra disk writes, then the optional start. Every failure is a
// partial success: the clone is kept and the user gets a warning. A failed tag,
// address, login or extra disk also skips the start, so an unmanageable, locked or
// incomplete VM never runs.
func applyPostCloneConfig(ctx context.Context, cfg postCloneConfig, result *CreateResult) {
	if !applyCloneHardware(ctx, cfg, result) {
		return
	}

	addressApplied := applyCloneAddress(ctx, cfg, result)
	loginApplied := applyCloneLogin(ctx, cfg, result)

	applyCloneDiskResize(ctx, cfg, result)

	if !applyCloneExtraDisks(ctx, cfg, result) {
		return
	}

	if cfg.StartAfterCreate && addressApplied && loginApplied && cfg.Deps.Writer != nil {
		if err := cfg.Deps.Writer.Action(ctx, cfg.Node, cfg.VMID, "start"); err != nil {
			result.Warnings = append(result.Warnings, warnStartFailed)

			cfg.Deps.Log.ErrorContext(ctx, "post-clone start failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)
		}
	}
}

// applyCloneAddress gives the VM its reserved address before the first start.
// It returns false when the VM must stay stopped: with the template's own
// address it could disturb another machine.
func applyCloneAddress(ctx context.Context, cfg postCloneConfig, result *CreateResult) bool {
	if cfg.Address == nil || cfg.Deps.Writer == nil {
		return true
	}

	if err := cfg.Address.apply(ctx, cfg.Deps, cfg.Node, cfg.VMID); err != nil {
		result.Warnings = append(result.Warnings, warnAddressFailed)

		cfg.Deps.Log.ErrorContext(ctx, "post-clone network address failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)

		return false
	}

	return true
}

// applyCloneLogin sets the requested account before the first start. It returns
// false when the VM must stay stopped because nobody could sign in to it.
func applyCloneLogin(ctx context.Context, cfg postCloneConfig, result *CreateResult) bool {
	if cfg.Login == nil || cfg.Deps.Writer == nil {
		return true
	}

	if err := cfg.Deps.Writer.SetCloudInitLogin(ctx, cfg.Node, cfg.VMID, *cfg.Login); err != nil {
		result.Warnings = append(result.Warnings, warnLoginFailed)

		cfg.Deps.Log.ErrorContext(ctx, "post-clone cloud-init login failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)

		return false
	}

	return true
}

// applyCloneExtraDisks writes detailed-template extra disks after the clone
// has materialized. The warning ordinal counts the disks inherited from the
// template so it matches the disk labels in the wizard.
func applyCloneExtraDisks(ctx context.Context, cfg postCloneConfig, result *CreateResult) bool {
	if cfg.Deps.Writer == nil || len(cfg.Plan.extraDisks) == 0 {
		return true
	}

	inheritedDisks := max(cfg.Template.DiskCount, 1)
	for index, extra := range cfg.Plan.extraDisks {
		if _, err := cfg.Deps.Writer.AddDisk(ctx, cfg.Node, cfg.VMID, extra.bus, extra.storage, extra.sizeGB); err != nil {
			warning := fmt.Sprintf(warnExtraDiskFailed, inheritedDisks+index+1)
			result.Warnings = append(result.Warnings, warning)

			cfg.Deps.Log.WarnContext(ctx, "post-clone extra disk add failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "bus", extra.bus, "storage", extra.storage, "sizeGb", extra.sizeGB, "error", err)

			return false
		}
	}

	return true
}

// applyCloneHardware applies hardware overrides when the caller explicitly
// supplied a profile or CPU/memory, and always stamps the mandatory pvmss tag.
// Without an override only SetTags runs: UpdateHardware would shrink the clone
// to the plan's minimums (1 vCPU / 128 MB). It returns false when the tag could
// not be set: Resolve() then answers ErrNotFound and nobody can manage the VM.
func applyCloneHardware(ctx context.Context, cfg postCloneConfig, result *CreateResult) bool {
	if cfg.Deps.Writer == nil {
		return true
	}

	if cfg.HardwareOverride {
		err := cfg.Deps.Writer.UpdateHardware(ctx, cfg.Node, cfg.VMID, cfg.Plan.sockets, cfg.Plan.cpuCores, cfg.Plan.memoryMB, cfg.Tags)
		if err == nil {
			return true
		}

		result.Warnings = append(result.Warnings, warnHardwareFailed)

		cfg.Deps.Log.ErrorContext(ctx, "post-clone hardware update failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)
	}

	if err := cfg.Deps.Writer.SetTags(ctx, cfg.Node, cfg.VMID, cfg.Tags); err != nil {
		result.Warnings = append(result.Warnings, warnTagFailed)

		cfg.Deps.Log.ErrorContext(ctx, "post-clone set tags failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)

		return false
	}

	return true
}

// applyCloneDiskResize enlarges the clone's disk when the plan's size exceeds
// the template's (Proxmox does not reduce disks).
func applyCloneDiskResize(ctx context.Context, cfg postCloneConfig, result *CreateResult) {
	if cfg.Deps.Writer == nil || cfg.Plan.diskGB <= cfg.Template.DiskSizeGB || cfg.DiskKey == "" {
		return
	}

	if err := cfg.Deps.Writer.ResizeDisk(ctx, cfg.Node, cfg.VMID, cfg.DiskKey, cfg.Plan.diskGB); err != nil {
		result.Warnings = append(result.Warnings, warnResizeFailed)

		cfg.Deps.Log.ErrorContext(ctx, "post-clone disk resize failed", "component", "vm", "cluster", cfg.ClusterName, "vmid", cfg.VMID, "error", err)
	}
}

// buildTags returns the request's tags with the mandatory "pvmss" tag appended
// when absent. Shared by both creation paths.
func buildTags(req CreateRequest) []string {
	tags := append([]string(nil), req.Tags...)
	if !slices.Contains(tags, "pvmss") {
		tags = append(tags, "pvmss")
	}

	return tags
}

// primaryDiskKey returns the Proxmox disk key (e.g. "scsi0") for the clone's
// primary disk, derived from the template's disk bus. The clone inherits the
// template's disk bus, not the plan's catalog-approved default.
func primaryDiskKey(bus string) string {
	if bus == "" {
		return "scsi0"
	}

	return bus + "0"
}
