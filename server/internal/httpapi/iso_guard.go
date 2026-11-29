package httpapi

import (
	"context"
	"fmt"
	"pvmss/server/internal/catalog"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/store"
	"pvmss/server/internal/vm"
)

// isoGuardFor builds the pre-start ISO check for one cluster: its approved
// catalog ISOs plus, when the client can list them, the ISOs on storage.
func isoGuardFor(ctx context.Context, st *store.Store, clients cluster.ClientProvider, clusterName string) (*vm.ISOGuard, error) {
	resources, err := catalog.ApprovedResources(ctx, st, clusterName)
	if err != nil {
		return nil, fmt.Errorf("load iso catalog: %w", err)
	}

	// No lister (unknown cluster client) only skips the presence check.
	lister, _ := resolveCapability[vm.ISOLister](clients, nil, clusterName, "ISOLister")

	return &vm.ISOGuard{Approved: resources.ISOs, Lister: lister}, nil
}
