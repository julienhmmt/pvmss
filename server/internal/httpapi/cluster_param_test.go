//nolint:wsl_v5 // table-driven parameter cases keep expected outcomes adjacent
package httpapi_test

import (
	"pvmss/server/internal/httpapi"
	"testing"
)

type clusterNameLister struct {
	names []string
}

func (lister clusterNameLister) List() []string {
	return lister.names
}

//nolint:paralleltest // table cases share the lister fixture; wire values are explicit
func TestResolveClusterValue(t *testing.T) {
	tests := []struct {
		name      string
		clusters  []string
		requested string
		want      string
		wantError bool
	}{
		{name: "sole cluster defaults", clusters: []string{auditTestCluster}, want: auditTestCluster},
		{name: "multiple clusters require choice", clusters: []string{auditTestCluster, crossSecondaryCluster}, wantError: true},
		{name: "explicit choice passes through", clusters: []string{auditTestCluster, crossSecondaryCluster}, requested: crossSecondaryCluster, want: crossSecondaryCluster},
		{name: "unknown cluster rejected", clusters: []string{auditTestCluster}, requested: "ghost", wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := httpapi.ResolveClusterValue(test.requested, clusterNameLister{names: test.clusters})
			if test.wantError {
				if err == nil {
					t.Fatal("ResolveClusterValue returned nil error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveClusterValue: %v", err)
			}
			if got != test.want {
				t.Fatalf("cluster = %q, want %q", got, test.want)
			}
		})
	}
}
