package vm_test

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/vm"
	"slices"
	"strings"
	"testing"
)

const (
	loginUser     = "debian"
	loginPassword = "correct horse"
)

type failLoginWriter struct{ *clustertest.Cluster }

func (failLoginWriter) SetCloudInitLogin(context.Context, string, int, cluster.CloudInitLogin) error {
	return errors.New("injected login failure")
}

func templateLoginRequest(templateID int) vm.CreateRequest {
	req := templateRequest(templateID)
	req.StartAfterCreate = true
	req.CloudInit = &vm.CloudInitRequest{User: loginUser, Password: loginPassword}

	return req
}

func setsLogin(request pvemock.Request) bool { return request.Form.Has("ciuser") }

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

	writes := clustertest.For(t).WritesTo(result.VMID)
	login, start := slices.IndexFunc(writes, setsLogin), slices.Index(clustertest.Steps(writes), actionStart)

	if login < 0 || start < login {
		t.Fatalf("writes = %q, want the login before the start", clustertest.Lines(writes))
	}

	if form := writes[login].Form; form.Get("ciuser") != loginUser || form.Get("cipassword") != loginPassword {
		t.Errorf("ciuser = %q, want the requested account", form.Get("ciuser"))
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

	steps := clustertest.Steps(clustertest.For(t).WritesTo(result.VMID))
	if slices.Contains(steps, actionStart) || !slices.Contains(steps, "resize scsi0") {
		t.Errorf("steps = %q, want a resize and no start", steps)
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

		if err != nil && strings.Contains(err.Error(), loginPassword) {
			t.Errorf("%s: error repeats the password", name)
		}
	}

	if writes := clustertest.For(t).Writes(); len(writes) > 0 {
		t.Errorf("writes = %q, want none", clustertest.Lines(writes))
	}
}
