package vm_test

import (
	"context"
	"errors"
	"log/slog"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/policy"
	"pvmss/server/internal/vm"
	"slices"
	"testing"
)

var errStepRefused = errors.New("step refused")

const (
	stepHardware = "set-hardware"
	stepTags     = "set-tags"
	stepResize   = "resize-disk"
)

// partialWriter refuses the listed post-clone steps and records the actions.
type partialWriter struct {
	*clustertest.Cluster
	refuse  []string
	actions *[]string
}

func (w partialWriter) step(name string) error {
	*w.actions = append(*w.actions, name)

	if slices.Contains(w.refuse, name) {
		return errStepRefused
	}

	return nil
}

func (w partialWriter) UpdateHardware(context.Context, string, int, int, int, int, []string) error {
	return w.step(stepHardware)
}

func (w partialWriter) SetTags(context.Context, string, int, []string) error { return w.step(stepTags) }

func (w partialWriter) ResizeDisk(context.Context, string, int, string, int) error {
	return w.step(stepResize)
}

func (w partialWriter) Action(_ context.Context, _ string, _ int, action string) error {
	return w.step(action)
}

// TestCreate_TemplateClone_PartialFailuresWarn - a post-clone step that fails
// keeps the clone but must reach the user, and a clone without the pvmss tag
// must not run: PVMSS cannot manage it.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_PartialFailuresWarn(t *testing.T) {
	const (
		tagWarning      = "the pvmss tag could not be set; the VM was left stopped"
		hardwareWarning = "the hardware settings could not be applied"
	)

	tests := []struct {
		name    string
		refuse  []string
		actions []string
		want    []string
	}{
		{name: "hardware only", refuse: []string{stepHardware}, actions: []string{stepHardware, stepTags, stepResize, actionStart}, want: []string{hardwareWarning}},
		{name: "hardware and tag", refuse: []string{stepHardware, stepTags}, actions: []string{stepHardware, stepTags}, want: []string{hardwareWarning, tagWarning}},
		{name: "resize", refuse: []string{stepResize}, actions: []string{stepHardware, stepResize, actionStart}, want: []string{"the disk could not be resized"}},
		{name: "power on", refuse: []string{actionStart}, actions: []string{stepHardware, stepResize, actionStart}, want: []string{"the VM could not be started; the VM was left stopped"}},
	}
	for _, test := range tests { //nolint:paralleltest // serial: shared fake VM and database fixtures
		t.Run(test.name, func(t *testing.T) {
			fixture := newCreateFixture(t)
			req := templateRequest(9000)
			req.StartAfterCreate = true
			req.Disk.SizeGB += 10

			var actions []string

			result, err := vm.Create(context.Background(), aliceIdentity(), req.Cluster, req, vm.CreateDeps{
				Store: fixture.store, Creator: fixture.fake, FreeSpace: fixture.fake, Audit: fixture.store,
				Writer: partialWriter{Cluster: fixture.fake, refuse: test.refuse, actions: &actions},
				Log:    slog.New(slog.DiscardHandler), Policy: policy.New(fixture.store, nil),
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			if !slices.Equal(result.Warnings, test.want) {
				t.Errorf("warnings = %q, want %q", result.Warnings, test.want)
			}

			if !slices.Equal(actions, test.actions) {
				t.Errorf("actions = %v, want %v", actions, test.actions)
			}
		})
	}
}

// TestCreate_TemplateClone_FailedCloneSparesRecycledVMID - Proxmox frees the
// VMID of a failed clone, so another VM may hold it when the rollback runs.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_FailedCloneSparesRecycledVMID(t *testing.T) {
	shortenTaskPolls(t)

	fixture := newCreateFixture(t)

	fixture.fake.Mock.FailNextTask("clone: disk allocation failed")

	writer := &deleteRecorder{Cluster: fixture.fake, vmName: "someone-elses-vm"}
	req := templateRequest(9000)

	_, err := vm.Create(context.Background(), aliceIdentity(), req.Cluster, req, vm.CreateDeps{
		Store: fixture.store, Creator: fixture.fake, Writer: writer, FreeSpace: fixture.fake, Audit: fixture.store,
		Log: slog.New(slog.DiscardHandler), Policy: policy.New(fixture.store, nil),
	})
	if err == nil {
		t.Fatal("Create: nil error, want the clone task failure")
	}

	if writer.deletes != 0 {
		t.Fatalf("Delete calls = %d, want 0 (the VMID belongs to another VM)", writer.deletes)
	}
}
