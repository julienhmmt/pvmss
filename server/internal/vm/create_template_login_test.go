package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/vm"
	"slices"
	"strings"
	"testing"
)

const actionSetLogin = "set_cloudinit_login"

type failLoginWriter struct{ cluster.Fake }

func (failLoginWriter) SetCloudInitLogin(context.Context, string, int, cluster.CloudInitLogin) error {
	return errors.New("injected login failure")
}

func templateLoginRequest(templateID int) vm.CreateRequest {
	req := templateRequest(templateID)
	req.StartAfterCreate = true
	req.CloudInit = &vm.CloudInitRequest{User: cluster.FakeCloudInitUser, Password: "correct horse"}

	return req
}

func fakeActions(vmid int) []string {
	var actions []string
	for _, call := range cluster.FakeCallsFor(vmid) {
		actions = append(actions, call.Action)
	}

	return actions
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_LoginBeforeStart(t *testing.T) {
	fixture := newCreateFixture(t)

	result, err := fixture.create(t, aliceIdentity(), templateLoginRequest(9000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", result.Warnings)
	}

	actions := fakeActions(result.VMID)
	login, start := slices.Index(actions, actionSetLogin), slices.Index(actions, actionStart)

	if login < 0 || start < login {
		t.Fatalf("actions = %v, want the login before the start", actions)
	}

	if got := cluster.FakeCallsFor(result.VMID)[login].CloudInitData; got.User != cluster.FakeCloudInitUser || got.Password != "correct horse" {
		t.Errorf("login = %+v, want the requested account", got)
	}
}

// A VM nobody can sign in to must not run, but its disks are still finished.
//
//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_TemplateClone_LoginFailureKeepsStopped(t *testing.T) {
	fixture := newCreateFixture(t)

	result, err := createTemplateWithWriter(t, fixture, failLoginWriter{fixture.fake}, templateLoginRequest(9000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	want := []string{"the login could not be applied; the VM was left stopped"}
	if !slices.Equal(result.Warnings, want) {
		t.Errorf("warnings = %v, want %v", result.Warnings, want)
	}

	actions := fakeActions(result.VMID)
	if slices.Contains(actions, actionStart) || !slices.Contains(actions, "resize_disk") {
		t.Errorf("actions = %v, want a resize and no start", actions)
	}
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestCreate_LoginRefusedBeforeClone(t *testing.T) {
	fixture := newCreateFixture(t)

	for name, req := range map[string]vm.CreateRequest{"template without cloud-init": templateLoginRequest(9001), "no template": templateLoginRequest(0)} {
		_, err := createTemplateWithWriter(t, fixture, fixture.fake, req)
		if !errors.Is(err, vm.ErrInvalidCloudInit) {
			t.Errorf("%s: err = %v, want ErrInvalidCloudInit", name, err)
		}

		if err != nil && strings.Contains(err.Error(), "correct horse") {
			t.Errorf("%s: error repeats the password", name)
		}
	}

	if calls := cluster.FakeCalls(); slices.ContainsFunc(calls, func(call cluster.FakeCall) bool { return call.Action == "clone" }) {
		t.Errorf("calls = %+v, want no clone", calls)
	}
}
