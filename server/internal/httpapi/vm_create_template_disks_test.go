package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/clustertest"
	"slices"
	"strings"
	"testing"
)

var errHTTPAddDiskInjected = errors.New("injected add disk failure")

// failFirstAddDiskClient is a full fake cluster client whose first post-clone
// disk write fails, so the handler test can observe the partial-clone warning.
type failFirstAddDiskClient struct {
	*clustertest.Cluster
	failed bool
}

func (client *failFirstAddDiskClient) AddDisk(ctx context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error) {
	if !client.failed {
		client.failed = true
		return "", errHTTPAddDiskInjected
	}

	return client.Cluster.AddDisk(ctx, node, vmid, bus, storage, sizeGB)
}

//nolint:paralleltest // serial: shared fake VM and database fixtures
func TestVMCreate_TemplateExtraDiskWarning(t *testing.T) {
	client := &failFirstAddDiskClient{Cluster: clustertest.For(t)}
	handler, authHandler, st := newVMCreateHandlerWithClient(t, client)
	seedApprovedTemplate(t, st)
	cookie := loginCookie(t, authHandler, `{"username":"alice","password":"pvmss-alice"}`)

	response := postVMCreate(t, handler, `{
		"cluster":"default",
		"name":"clone-extras",
		"templateId":9000,
		"cpuCores":2,
		"memoryMB":2048,
		"disk":{"storage":"local","sizeGB":20},
		"disks":[
			{"bus":"scsi","storage":"local","sizeGB":5},
			{"bus":"sata","storage":"local","sizeGB":7}
		],
		"network":[{"bridge":"vmbr0","model":"virtio"}],
		"startAfterCreate":true
	}`, cookie)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body.String())
	}

	var body struct {
		VMID     int      `json:"vmid"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 202 body: %v", err)
	}

	if len(body.Warnings) != 1 || !strings.Contains(body.Warnings[0], "extra disk 2") {
		t.Fatalf("warnings = %v, want one warning naming extra disk 2", body.Warnings)
	}

	steps := clustertest.Steps(clustertest.For(t).WritesTo(body.VMID))
	if slices.Contains(steps, "config sata0") || slices.Contains(steps, "start") {
		t.Fatalf("steps = %q, want nothing after the first add failed", steps)
	}

	snap, err := clustertest.For(t).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	for _, machine := range snap.VMs {
		if machine.VMID == body.VMID {
			if machine.Status != cluster.VMStopped {
				t.Fatalf("clone status = %q, want stopped", machine.Status)
			}

			return
		}
	}

	t.Fatalf("clone %d missing after partial disk failure", body.VMID)
}
