package pools_test

import (
	"context"
	"errors"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/pools"
	"slices"
	"testing"
)

var errStep = errors.New("step failed")

// stepClient records the provisioning calls and fails the one named failAt.
type stepClient struct {
	*clustertest.Cluster

	failAt string
	calls  []string
}

func (c *stepClient) step(name string) error {
	c.calls = append(c.calls, name)
	if name == c.failAt {
		return errStep
	}

	return nil
}

func (*stepClient) ListPools(context.Context) ([]cluster.Pool, error) {
	return []cluster.Pool{{Name: "pvmss-existing"}}, nil
}

func (c *stepClient) EnsurePoolRole(context.Context) error { return c.step("role") }

func (c *stepClient) EnsurePoolUser(_ context.Context, pool, _ string) (string, error) {
	return pool + "@pve", c.step("user")
}

func (c *stepClient) SetUserPassword(context.Context, string, string) error {
	return c.step("password")
}

func (c *stepClient) CreatePool(context.Context, string, string) error { return c.step("pool") }

func (c *stepClient) SetPoolACL(context.Context, string, string, string) error { return c.step("ACL") }

// On Proxmox, setting the password drops the user's ACL, so the grant must
// always come last.
func TestProvisioning_StepOrderAndFailures(t *testing.T) {
	t.Parallel()

	admin := auth.Identity{IsAdmin: true}
	flows := map[string]struct {
		steps []string
		run   func(context.Context, cluster.Client) error
	}{
		"create": {
			steps: []string{"role", "user", "password", "pool", "ACL"},
			run: func(ctx context.Context, client cluster.Client) error {
				_, err := pools.CreateManaged(ctx, admin, client, nil, "", "new", "")
				return err
			},
		},
		"reset": {
			steps: []string{"role", "user", "password", "ACL"},
			run: func(ctx context.Context, client cluster.Client) error {
				_, err := pools.ResetManagedPassword(ctx, admin, client, nil, "", "pvmss-existing", "")
				return err
			},
		},
	}

	for name, flow := range flows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			client := &stepClient{Cluster: clustertest.For(t)}
			if err := flow.run(t.Context(), client); err != nil || !slices.Equal(client.calls, flow.steps) {
				t.Fatalf("calls = %v, %v, want %v", client.calls, err, flow.steps)
			}

			for i, step := range flow.steps {
				client := &stepClient{Cluster: clustertest.For(t), failAt: step}

				var failure *pools.ProvisionError
				if err := flow.run(t.Context(), client); !errors.As(err, &failure) || failure.Step != step || !errors.Is(err, errStep) {
					t.Errorf("failure at %q = %v, want a ProvisionError for that step", step, err)
				}

				if !slices.Equal(client.calls, flow.steps[:i+1]) {
					t.Errorf("failure at %q made calls %v, want it to stop there", step, client.calls)
				}
			}
		})
	}
}
