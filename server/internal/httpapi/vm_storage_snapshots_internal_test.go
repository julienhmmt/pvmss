package httpapi

import (
	"pvmss/server/internal/cluster"
	"testing"
)

func TestStorageSnapshots(t *testing.T) {
	t.Parallel()

	yes, no := true, false

	for plugin, want := range map[string]*bool{
		"nfs": &yes, "dir": &yes, "lvmthin": &yes, "zfspool": &yes, "btrfs": &yes, "iscsi": &no, "lvm": nil, "third-party": nil,
	} {
		got := storageSnapshots(cluster.Storage{PluginType: plugin})
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("storageSnapshots(%s) = %v, want %v", plugin, got, want)
		}
	}
}
