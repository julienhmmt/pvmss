package vm

import (
	"context"
	"errors"
	"fmt"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/logctx"
	"pvmss/server/internal/store"
)

// ErrTemplateChanged means the VMID now holds another template than the one confirmed.
var ErrTemplateChanged = errors.New("the template has changed since the page was loaded")

// TemplateClient is what changing a template needs from a cluster.
type TemplateClient interface {
	cluster.Client
	cluster.TemplateWriter
}

// UpdateTemplate writes the settings of a template to Proxmox. Existing VMs keep theirs.
func UpdateTemplate(ctx context.Context, st *store.Store, client TemplateClient, clusterName string, vmid int, settings cluster.TemplateSettings) error {
	if err := checkTechnicalRange(settings.Sockets, settings.Cores, settings.MemoryMB, MinDiskGB); err != nil {
		return err
	}

	// The lookup also keeps ordinary VMs out of reach: they are never found here.
	live, err := client.TemplateByVMID(ctx, vmid)
	if err != nil {
		return err
	}

	if live.DiskUnreadable {
		return catalog.ErrTemplateUnreadable
	}

	// Proxmox accepts names that PVMSS does not: only a new one has to pass.
	if settings.Name != live.Name {
		if err := ValidateName(settings.Name); err != nil {
			return err
		}
	}

	if err := client.UpdateTemplate(ctx, live.Node, vmid, settings); err != nil {
		return fmt.Errorf("update template: %w", err)
	}

	live.Name = settings.Name

	return catalog.UnpinTemplate(context.WithoutCancel(ctx), st, clusterName, live)
}

// DestroyTemplate deletes a template from Proxmox, then its approval. name is
// the one the administrator confirmed: Proxmox gives the VMID of a deleted
// template to the next machine, so an old page could point at another one.
func DestroyTemplate(ctx context.Context, st *store.Store, client TemplateClient, clusterName string, vmid int, name string) error {
	live, err := client.TemplateByVMID(ctx, vmid)
	if err != nil {
		return err
	}

	if err := checkConfirmedName(ctx, st, clusterName, live, name); err != nil {
		return err
	}

	if err := client.Delete(ctx, live.Node, vmid); err != nil {
		return fmt.Errorf("delete template: %w", err)
	}

	// The template is gone: a leftover approval only shows as missing in the list.
	ctx = context.WithoutCancel(ctx)
	if err := catalog.DeleteTemplate(ctx, st, clusterName, vmid); err != nil && !errors.Is(err, catalog.ErrTemplateNotFound) {
		logctx.From(ctx).WarnContext(ctx, "template deleted but its approval remains", "component", "vm", "cluster", clusterName, "vmid", vmid, "error", err)
	}

	return nil
}

// checkConfirmedName accepts the template's name in Proxmox, or the one an
// earlier version pinned in PVMSS, which the list still shows.
func checkConfirmedName(ctx context.Context, st *store.Store, clusterName string, live cluster.TemplateVM, name string) error {
	if name == live.Name {
		return nil
	}

	rows, err := st.CatalogTemplatesEnabled(ctx, clusterName)
	if err != nil {
		return err
	}

	for _, row := range rows {
		if row.VMID == live.VMID && row.OverrideDiscovery && row.Name == name {
			return nil
		}
	}

	return ErrTemplateChanged
}
