// Package clustertest gives tests a mock Proxmox cluster behind the client
// PVMSS uses in production.
package clustertest

import (
	"cmp"
	"maps"
	"net/http"
	"net/http/httptest"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Name is the PVMSS key of the cluster New registers.
const Name = "default"

// Cluster is a real Proxmox client and the mock server that answers it.
type Cluster struct {
	cluster.Proxmox

	Mock *pvemock.Server
	URL  string
}

var clusters sync.Map // test name -> *Cluster

// New starts a pristine demo cluster for t. For returns it until t ends.
func New(tb testing.TB) *Cluster {
	tb.Helper()

	return NewWith(tb, pvemock.Demo())
}

// NewWith is New with another dataset.
func NewWith(tb testing.TB, data pvemock.Dataset) *Cluster {
	tb.Helper()

	c := Start(tb, Name, data)

	clusters.Store(tb.Name(), c)
	tb.Cleanup(func() { clusters.CompareAndDelete(tb.Name(), c) })

	return c
}

// For returns the cluster of t or of its closest parent, and starts one if there is none.
func For(tb testing.TB) *Cluster {
	tb.Helper()

	for name := tb.Name(); ; {
		if c, ok := clusters.Load(name); ok {
			if found, isCluster := c.(*Cluster); isCluster {
				return found
			}
		}

		cut := strings.LastIndexByte(name, '/')
		if cut < 0 {
			return New(tb)
		}

		name = name[:cut]
	}
}

// Start serves data as an extra cluster called name, which For does not return.
func Start(tb testing.TB, name string, data pvemock.Dataset) *Cluster {
	tb.Helper()

	mock := pvemock.New(data)
	server := httptest.NewServer(mock)
	tb.Cleanup(server.Close)

	return &Cluster{Proxmox: connect(tb, name, server.URL), Mock: mock, URL: server.URL}
}

// Unreachable returns the client of a cluster that refuses connections.
func Unreachable(tb testing.TB) cluster.Proxmox {
	tb.Helper()

	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	return connect(tb, Name, server.URL)
}

// Registry connects to one mock cluster per name: "default" is the cluster of
// the test, "secondary" the smaller demo cluster and "offline-demo" is
// unreachable. Any other name gets its own demo cluster.
func Registry(tb testing.TB, names ...string) *cluster.Registry {
	tb.Helper()

	rows := make([]store.ClusterRow, len(names))
	for i, name := range names {
		rows[i] = row(name, address(tb, name))
	}

	registry, err := cluster.NewRegistry(cluster.SourceProxmox, rows)
	if err != nil {
		tb.Fatalf("clustertest: %v", err)
	}

	return registry
}

func address(tb testing.TB, name string) string {
	tb.Helper()

	switch name {
	case Name:
		return For(tb).URL
	case "secondary":
		return Start(tb, name, pvemock.Secondary()).URL
	case "offline-demo":
		return Unreachable(tb).BaseURL
	default:
		return Start(tb, name, pvemock.Demo()).URL
	}
}

func row(name, address string) store.ClusterRow {
	return store.ClusterRow{Name: name, URL: address, TokenID: pvemock.TokenID, TokenSecret: pvemock.TokenSecret}
}

func connect(tb testing.TB, name, address string) cluster.Proxmox {
	tb.Helper()

	registry, err := cluster.NewRegistry(cluster.SourceProxmox, []store.ClusterRow{row(name, address)})
	if err != nil {
		tb.Fatalf("clustertest: %v", err)
	}

	client, err := registry.Client(name)
	if err != nil {
		tb.Fatalf("clustertest: %v", err)
	}

	proxmox, ok := client.(cluster.Proxmox)
	if !ok {
		tb.Fatalf("clustertest: client is %T", client)
	}

	return proxmox
}

// Writes returns the requests that changed the cluster, oldest first. Sign-ins do not count.
func (c *Cluster) Writes() []pvemock.Request {
	var writes []pvemock.Request

	for _, request := range c.Mock.Requests() {
		if request.Method != http.MethodGet && request.Path != "/access/ticket" {
			writes = append(writes, request)
		}
	}

	return writes
}

// WritesTo returns the requests that created or changed guest vmid, oldest first.
func (c *Cluster) WritesTo(vmid int) []pvemock.Request {
	id := strconv.Itoa(vmid)

	return slices.DeleteFunc(c.Writes(), func(request pvemock.Request) bool {
		// A create names its guest in vmid, a clone in newid.
		target := cmp.Or(request.Form.Get("newid"), request.Form.Get("vmid"))
		if target != "" {
			return target != id
		}

		return !strings.Contains(request.Path+"/", "/qemu/"+id+"/")
	})
}

// Lines returns the method and path of each request.
func Lines(requests []pvemock.Request) []string {
	lines := make([]string, len(requests))
	for i, request := range requests {
		lines[i] = request.String()
	}

	return lines
}

// AddUsers creates accounts such as "jane@corp", which have no password.
func (c *Cluster) AddUsers(ids ...string) {
	c.Mock.Change(func(data *pvemock.Dataset) {
		for _, id := range ids {
			data.Users[id] = &pvemock.User{}
		}
	})
}

// RemovePoolRole drops the role PVMSS grants on its pools, as on a new cluster.
func (c *Cluster) RemovePoolRole() {
	c.Mock.Change(func(data *pvemock.Dataset) { delete(data.Roles, "PVMSSUser") })
}

// EnrollSecondFactor turns TOTP on for an account and returns its current code.
func (c *Cluster) EnrollSecondFactor(tb testing.TB, user, password string) string {
	tb.Helper()

	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" //nolint:gosec // RFC 6238 test key

	code := TOTPCode(tb, secret)

	if _, err := c.EnrollTOTP(tb.Context(), user, password, secret, code); err != nil {
		tb.Fatalf("clustertest: %v", err)
	}

	return code
}

// TOTPCode returns the current code of a TOTP secret.
func TOTPCode(tb testing.TB, secret string) string {
	tb.Helper()

	code, err := pvemock.TOTPCode(secret, time.Now())
	if err != nil {
		tb.Fatalf("clustertest: %v", err)
	}

	return code
}

// Steps names what each request does to its guest: "create", "clone",
// "delete", "start", "resize scsi0", "migrate", or "config" followed by the
// keys it sets, such as "config cores,memory".
func Steps(requests []pvemock.Request) []string {
	steps := make([]string, len(requests))
	for i, request := range requests {
		steps[i] = step(request)
	}

	return steps
}

func step(request pvemock.Request) string {
	// "", nodes, <node>, qemu, <vmid>, <verb>, <detail>
	parts := strings.Split(request.Path, "/")

	switch {
	case len(parts) < 4 || parts[3] != "qemu":
		return request.String()
	case len(parts) == 4:
		return "create"
	case len(parts) == 5:
		return "delete"
	case parts[5] == "status":
		return parts[6]
	case parts[5] == "resize":
		return "resize " + request.Form.Get("disk")
	case parts[5] == "config":
		keys := slices.Sorted(maps.Keys(request.Form))
		keys = slices.DeleteFunc(keys, func(key string) bool { return key == "digest" })

		return "config " + strings.Join(keys, ",")
	default:
		return strings.Join(parts[5:], "/")
	}
}
