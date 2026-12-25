package httpapi

import (
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"testing"
)

// The storage.cfg `shared` flag marks a plugin that is not shared by nature,
// such as a `dir` on an NFS mount.
func TestNodeInventory_SharedStorage(t *testing.T) {
	t.Parallel()

	index := &inventory.Index{StoragesByNode: map[string][]cluster.Storage{"n1": {
		{Name: "plain", Node: "n1", PluginType: "dir"},
		{Name: "flagged", Node: "n1", PluginType: "dir", Shared: true},
		{Name: "by-plugin", Node: "n1", PluginType: "nfs"},
		{Name: "by-type", Node: "n1", Type: "rbd"},
	}}}

	want := map[string]bool{"plain": false, "flagged": true, "by-plugin": true, "by-type": true}
	for _, storage := range nodeInventory(index, "n1").Storages {
		if storage.Shared != want[storage.Name] {
			t.Errorf("%s: shared = %t, want %t", storage.Name, storage.Shared, want[storage.Name])
		}

		delete(want, storage.Name)
	}

	if len(want) != 0 {
		t.Errorf("storages missing from the page: %v", want)
	}
}
