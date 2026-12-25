package httpapi

import (
	"context"
	"fmt"
	"pvmss/server/internal/vm"
	"testing"
	"time"
)

const testRefresherClusterALabel = "cluster-a"

// mockRefresher is a test double for vm.IndexRefresher that carries a label so
// the caller can assert which refresher was returned.
type mockRefresher struct {
	label string
}

func (m mockRefresher) Refresh(_ context.Context) (time.Time, error) {
	return time.Now(), nil
}

// mockRefresherResolver is a test double for ClusterRefresherResolver.
type mockRefresherResolver struct {
	refreshers map[string]vm.IndexRefresher
}

func (m mockRefresherResolver) RefresherFor(cluster string) (vm.IndexRefresher, error) {
	if r, ok := m.refreshers[cluster]; ok {
		return r, nil
	}

	return nil, fmt.Errorf("cluster %q not found", cluster)
}

func TestRefresherOrMissing(t *testing.T) {
	t.Parallel()

	known := mockRefresher{label: testRefresherClusterALabel}
	resolver := mockRefresherResolver{refreshers: map[string]vm.IndexRefresher{testRefresherClusterALabel: known}}

	if got := refresherOrMissing(resolver, testRefresherClusterALabel); got != known {
		t.Errorf("known cluster = %v, want its own refresher", got)
	}

	for name, got := range map[string]vm.IndexRefresher{
		"unknown cluster": refresherOrMissing(resolver, "cluster-b"),
		"no resolver":     refresherOrMissing(nil, testRefresherClusterALabel),
	} {
		if _, err := got.Refresh(context.Background()); err == nil {
			t.Errorf("%s: refresh succeeded, want an error and never another cluster's refresher", name)
		}
	}
}
