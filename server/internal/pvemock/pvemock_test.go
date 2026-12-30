package pvemock_test

import (
	"context"
	"encoding/base32"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/pvemock"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const node = pvemock.Node01

// connect starts a mock cluster and returns it with the client PVMSS uses in production.
func connect(t *testing.T) (*pvemock.Server, cluster.Proxmox) {
	t.Helper()

	mock := pvemock.New(pvemock.Demo())
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)

	return mock, proxmoxClient(t, server.URL)
}

func proxmoxClient(t *testing.T, address string) cluster.Proxmox {
	t.Helper()

	registry, err := cluster.NewRegistry([]store.ClusterRow{
		{Name: "default", URL: address, TokenID: pvemock.TokenID, TokenSecret: pvemock.TokenSecret},
	})
	must(t, err)

	client, err := registry.Client("default")
	must(t, err)

	proxmox, ok := client.(cluster.Proxmox)
	if !ok {
		t.Fatalf("client is %T, want cluster.Proxmox", client)
	}

	return proxmox
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func wantRejection(t *testing.T, err error, message string) {
	t.Helper()

	if !errors.Is(err, cluster.ErrClusterRejected) || !strings.Contains(err.Error(), message) {
		t.Fatalf("error = %v, want a rejection containing %q", err, message)
	}
}

// finish polls a task and checks that it succeeds.
func finish(t *testing.T, client cluster.Proxmox, upid string) {
	t.Helper()

	status, err := client.TaskStatus(t.Context(), upid)
	must(t, err)

	if status.State != cluster.TaskOK {
		t.Fatalf("task %s = %+v, want ok", upid, status)
	}
}

func TestInventory(t *testing.T) {
	t.Parallel()

	mock := pvemock.New(onlineOnly(pvemock.Demo()))
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)

	snap, err := proxmoxClient(t, server.URL).Snapshot(t.Context())
	must(t, err)

	if len(snap.Nodes) != 3 || len(snap.VMs) != 24 || snap.ProxmoxVersion == "" {
		t.Fatalf("got %d nodes, %d VMs, version %q", len(snap.Nodes), len(snap.VMs), snap.ProxmoxVersion)
	}

	index := slices.IndexFunc(snap.VMs, func(vm cluster.VM) bool { return vm.VMID == 101 })
	vm := snap.VMs[index]

	if len(vm.Disks) != 2 || vm.DiskTotal != 42<<30 || vm.CDROM.State != cluster.CDROMMounted || vm.HasSerial || !vm.Agent {
		t.Errorf("VM 101 = %+v", vm)
	}

	if paused := snap.VMs[slices.IndexFunc(snap.VMs, func(vm cluster.VM) bool { return vm.VMID == 113 })]; paused.Status != cluster.VMPaused {
		t.Errorf("VM 113 status = %q, want paused", paused.Status)
	}
}

// onlineOnly drops the guests of the offline node, whose configuration cannot be read.
func onlineOnly(data pvemock.Dataset) pvemock.Dataset {
	for vmid, guest := range data.Guests {
		if guest.Node == pvemock.Node03 {
			delete(data.Guests, vmid)
		}
	}

	return data
}

func TestCatalogAndNodes(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	name, err := client.DisplayName(ctx)
	must(t, err)

	bridges, err := client.ListBridges(ctx)
	must(t, err)

	isos, err := client.ListISOs(ctx)
	must(t, err)

	template, err := client.TemplateByVMID(ctx, 9000)
	must(t, err)

	free, err := client.StorageFreeSpace(ctx, node, pvemock.StorageLocalLVM)
	must(t, err)

	flags, err := client.HostCPUFlags(ctx)
	must(t, err)

	if name != "pve-alpha" || len(bridges) != 6 || len(isos) != 3 || !template.CloudInitCapable || free <= 0 || len(flags) != 2 {
		t.Errorf("name %q, bridges %d, isos %d, template %+v, free %d, flags %d", name, len(bridges), len(isos), template, free, len(flags))
	}

	health, err := client.ReadNodeHealth(ctx, node)
	must(t, err)

	networks, err := client.ReadNodeNetwork(ctx, node)
	must(t, err)

	devices, err := client.ReadNodePCI(ctx, node)
	must(t, err)

	if health.CPUTotalThreads != 32 || len(networks) != 5 || len(devices) != 1 {
		t.Errorf("health %+v, networks %d, devices %d", health, len(networks), len(devices))
	}

	if _, err := client.ReadNodeHealth(ctx, pvemock.Node03); err == nil {
		t.Error("reading an offline node succeeded")
	}
}

func TestCreateConfigureDelete(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	vmid, err := client.NextVMID(ctx)
	must(t, err)

	spec := cluster.VMSpec{
		VMID: vmid, Node: node, Name: "new-vm", Pool: pvemock.PoolAlice, Tags: []string{"pvmss"}, Sockets: 1, CPUCores: 2, MemoryMB: 2048,
		Disks: []cluster.DiskSpec{{Storage: pvemock.StorageLocalLVM, SizeGB: 20, Bus: "scsi"}}, Network: cluster.NetworkSpec{{Bridge: "vmbr0", Model: "virtio"}},
		ISO: &cluster.ISOSpec{Storage: "local", File: "debian-12-generic-amd64.iso"}, BIOS: "ovmf", TPM: true, StartAfterCreate: true,
	}

	upid, err := client.CreateVM(ctx, spec)
	must(t, err)
	finish(t, client, upid)

	if _, err := client.CreateVM(ctx, spec); !errors.Is(err, cluster.ErrVMIDTaken) {
		t.Errorf("second create error = %v, want ErrVMIDTaken", err)
	}

	config, err := client.SnapshotConfig(ctx, node, vmid, "current")
	must(t, err)

	if !strings.HasPrefix(config["scsi0"], "local-lvm:vm-125-disk-") || !strings.HasSuffix(config["scsi0"], "size=20G") || !strings.HasPrefix(config["net0"], "virtio=BC:24:11:") {
		t.Errorf("config = %v", config)
	}

	if err := client.Delete(ctx, node, vmid); !errors.Is(err, cluster.ErrVMRunning) {
		t.Errorf("delete while running = %v, want ErrVMRunning", err)
	}

	must(t, client.Action(ctx, node, vmid, "stop"))

	key, err := client.AddDisk(ctx, node, vmid, "scsi", pvemock.StorageCeph, 5)
	must(t, err)
	must(t, client.ResizeDisk(ctx, node, vmid, key, 8))
	wantRejection(t, client.ResizeDisk(ctx, node, vmid, key, 2), "shrinking disks")
	must(t, client.DeleteDisk(ctx, node, vmid, "scsi0"))
	must(t, client.SetCDROM(ctx, node, vmid, cluster.CDROMState{State: cluster.CDROMEmpty}))
	must(t, client.SetBootOrder(ctx, node, vmid, []string{key}))
	must(t, client.UpdateHardware(ctx, node, vmid, 2, 3, 4096, []string{"pvmss", "big"}))
	must(t, client.Patch(ctx, node, vmid, "renamed", "a note"))
	must(t, client.UpdateNetwork(ctx, node, vmid, []cluster.NetworkInterface{{Index: 1, Bridge: "vmbr1", Model: "virtio"}}))
	must(t, client.RetrofitToSeaBIOS(ctx, node, vmid))

	config, err = client.SnapshotConfig(ctx, node, vmid, "current")
	must(t, err)

	for key, want := range map[string]string{
		"name": "renamed", "description": "a note", "sockets": "2", "cores": "3", "memory": "4096", "tags": "pvmss;big",
		"boot": "order=" + key, "ide2": "none,media=cdrom", "scsi0": "", "net0": "", "efidisk0": "", "bios": "",
	} {
		if config[key] != want {
			t.Errorf("%s = %q, want %q", key, config[key], want)
		}
	}

	if !strings.HasSuffix(config[key], "size=8G") {
		t.Errorf("%s = %q, want 8G", key, config[key])
	}

	wantRejection(t, client.Patch(ctx, node, vmid, "not a name!", ""), "valid DNS name")
	must(t, client.Delete(ctx, node, vmid))

	if _, err := client.VMStatus(ctx, node, vmid); err == nil {
		t.Error("the deleted VM still answers")
	}
}

func TestPowerActions(t *testing.T) {
	t.Parallel()

	mock, client := connect(t)
	ctx := t.Context()

	for _, step := range []struct {
		action string
		want   cluster.VMStatus
	}{
		{"pause", cluster.VMPaused},
		{"resume", cluster.VMRunning},
		{"reboot", cluster.VMRunning},
		{"shutdown", cluster.VMStopped},
		{"start", cluster.VMRunning},
	} {
		must(t, client.Action(ctx, node, 100, step.action))

		status, err := client.VMStatus(ctx, node, 100)
		must(t, err)

		if status.Status != step.want {
			t.Errorf("after %s: %s, want %s", step.action, status.Status, step.want)
		}
	}

	wantRejection(t, client.Action(ctx, node, 104, "reset"), "not running")

	// Starting a running or locked guest is accepted, then its task fails.
	for vmid, want := range map[int]string{100: "already running", 104: "VM is locked (backup)"} {
		mock.SetLock(104, "backup")

		upid, err := client.ActionTask(ctx, node, vmid, "start")
		must(t, err)

		status, err := client.TaskStatus(ctx, upid)
		must(t, err)

		if status.State != cluster.TaskError || !strings.Contains(status.ExitMessage, want) {
			t.Errorf("start %d = %+v, want %q", vmid, status, want)
		}
	}
}

func TestCloneAndMigrate(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	upid, err := client.CloneVM(ctx, cluster.CloneSpec{
		SourceNode: pvemock.Node02, SourceVMID: 9000, NewVMID: 300, Name: "from-template", Pool: pvemock.PoolBob, Full: true, Storage: pvemock.StorageCeph,
	})
	must(t, err)
	finish(t, client, upid)

	config, err := client.SnapshotConfig(ctx, pvemock.Node02, 300, "current")
	must(t, err)

	if config["name"] != "from-template" || !strings.HasPrefix(config["scsi0"], "ceph-data:vm-300-disk-0,") || config["template"] != "" {
		t.Errorf("clone config = %v", config)
	}

	created := strconv.Itoa(pvemock.CreationTime)
	if !strings.Contains(config["meta"], "ctime="+created+",rtime=") || strings.Contains(config["meta"], "rtime="+created) {
		t.Errorf("clone meta = %q, want the creation time of the template and a registration of its own", config["meta"])
	}

	// Guest 116 only uses shared storage; 100 has local disks.
	check, err := client.MigrationPrecheck(ctx, node, 116)
	must(t, err)

	if !slices.Equal(check.AllowedNodes, []string{pvemock.Node02}) || len(check.LocalDisks) != 0 {
		t.Errorf("precheck 116 = %+v", check)
	}

	upid, err = client.Migrate(ctx, node, 116, cluster.MigrateSpec{Target: pvemock.Node02, Online: true})
	must(t, err)
	finish(t, client, upid)

	if _, err := client.VMStatus(ctx, pvemock.Node02, 116); err != nil {
		t.Errorf("VM 116 is not on its new node: %v", err)
	}

	upid, err = client.Migrate(ctx, node, 100, cluster.MigrateSpec{Target: pvemock.Node02, Online: true})
	must(t, err)

	status, err := client.TaskStatus(ctx, upid)
	must(t, err)

	if status.State != cluster.TaskError || !strings.Contains(status.ExitMessage, "local disks") {
		t.Errorf("live migration with local disks = %+v", status)
	}
}

func TestSnapshots(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	upid, err := client.CreateSnapshot(ctx, node, 104, "before", "a note", false)
	must(t, err)
	finish(t, client, upid)
	must(t, client.UpdateHardware(ctx, node, 104, 1, 1, 1024, nil))

	saved, err := client.SnapshotConfig(ctx, node, 104, "before")
	must(t, err)

	if saved["memory"] != "8192" {
		t.Errorf("saved memory = %q", saved["memory"])
	}

	upid, err = client.RollbackSnapshot(ctx, node, 104, "before")
	must(t, err)
	finish(t, client, upid)

	config, err := client.SnapshotConfig(ctx, node, 104, "current")
	must(t, err)

	if config["memory"] != "8192" {
		t.Errorf("memory after rollback = %q", config["memory"])
	}

	upid, err = client.DeleteSnapshot(ctx, node, 104, "before")
	must(t, err)
	finish(t, client, upid)

	list, err := client.ListSnapshots(ctx, node, 104)
	must(t, err)

	if len(list) != 0 {
		t.Errorf("snapshots left: %+v", list)
	}
}

// A volume without snapshot support, here a raw TPM on a file storage, blocks the whole guest.
func TestSnapshotFeature(t *testing.T) {
	t.Parallel()

	server, client := connect(t)
	ctx := t.Context()

	server.Change(func(data *pvemock.Dataset) {
		data.Guests[104].Config["tpmstate0"] = pvemock.StorageLocal + ":104/vm-104-disk-1.raw,size=4M"
	})

	for vmid, want := range map[int]bool{103: true, 104: false} {
		got, err := client.SnapshotAvailable(ctx, node, vmid)
		must(t, err)

		if got != want {
			t.Errorf("SnapshotAvailable(%d) = %t, want %t", vmid, got, want)
		}
	}
}

// A guest PVMSS creates on a file storage, TPM included, can be snapshotted, and so can its copy.
func TestFileStorageGuestCanBeSnapshotted(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	upid, err := client.CreateVM(ctx, cluster.VMSpec{
		VMID: 950, Node: node, Name: "on-files", Sockets: 1, CPUCores: 1, MemoryMB: 512, BIOS: "ovmf", TPM: true,
		Disks: []cluster.DiskSpec{{Storage: pvemock.StorageLocal, SizeGB: 8, Bus: "scsi"}},
	})
	must(t, err)
	finish(t, client, upid)

	_, err = client.AddDisk(ctx, node, 950, "scsi", pvemock.StorageLocal, 4)
	must(t, err)

	upid, err = client.CloneVM(ctx, cluster.CloneSpec{SourceVMID: 950, SourceNode: node, NewVMID: 951, Name: "copy", Full: true, DiskStorages: []string{pvemock.StorageLocal}})
	must(t, err)
	finish(t, client, upid)

	for _, vmid := range []int{950, 951} {
		available, err := client.SnapshotAvailable(ctx, node, vmid)
		must(t, err)

		if !available {
			t.Errorf("guest %d cannot be snapshotted", vmid)
		}
	}
}

// Proxmox keeps the metrics of a destroyed guest under its VMID.
func TestMetricsSurviveDestroy(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	must(t, client.Delete(ctx, node, 104))

	upid, err := client.CloneVM(ctx, cluster.CloneSpec{SourceNode: pvemock.Node02, SourceVMID: 9000, NewVMID: 104, Name: "reused", Full: true})
	must(t, err)
	finish(t, client, upid)

	history, err := client.GetMetricsHistory(ctx, pvemock.Node02, 104, cluster.MetricsTimeframeHour)
	must(t, err)

	if history[0].MemoryUsed == 0 {
		t.Error("the metrics of the destroyed guest are gone")
	}
}

func TestMetricsAndGuestAgent(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	history, err := client.GetMetricsHistory(ctx, node, 100, cluster.MetricsTimeframeHour)
	must(t, err)

	current, err := client.GetMetricsCurrent(ctx, node, 100)
	must(t, err)

	if len(history) != 60 || history[59].CPUPercent <= 0 || current.MemoryUsed <= 0 || current.MemoryUsed > current.MemoryMax {
		t.Errorf("history %d points, current %+v", len(history), current)
	}

	guests, err := client.GuestNetworkInterfaces(ctx, node, 100)
	must(t, err)

	if len(guests) != 2 || !slices.Equal(guests[1].IPAddresses, []string{"10.10.100.10"}) {
		t.Errorf("guest interfaces = %+v", guests)
	}

	_, err = client.GuestNetworkInterfaces(ctx, node, 103)
	wantRejection(t, err, "No QEMU guest agent configured")
	_, err = client.GuestNetworkInterfaces(ctx, node, 104)
	wantRejection(t, err, "is not running")

	config, err := client.GetCloudInitConfig(ctx, node, 101)
	must(t, err)

	if config.User != "debian" || config.IPMode != cluster.CloudInitIPModeStatic || len(config.SSHKeys) != 1 || !strings.HasPrefix(config.SSHKeys[0], "ssh-ed25519 ") {
		t.Errorf("cloud-init = %+v", config)
	}
}

func TestAccountsAndPools(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	alice, err := client.Authenticate(ctx, pvemock.UserAlice, pvemock.PasswordAlice)
	must(t, err)

	admin, err := client.Authenticate(ctx, pvemock.UserAdmin, pvemock.PasswordAdmin)
	must(t, err)

	if alice.Pool != pvemock.PoolAlice || alice.IsAdmin || !admin.IsAdmin {
		t.Errorf("alice %+v, admin %+v", alice, admin)
	}

	if _, err := client.Authenticate(ctx, pvemock.UserAlice, "wrong"); !errors.Is(err, cluster.ErrNotFound) {
		t.Errorf("wrong password = %v", err)
	}

	must(t, client.EnsurePoolRole(ctx))
	must(t, client.CreatePool(ctx, "pvmss-dave", "Dave"))

	dave, err := client.EnsurePoolUser(ctx, "pvmss-dave", "first-password")
	must(t, err)
	must(t, client.SetPoolACL(ctx, dave, "pvmss-dave", "PVMSSUser"))
	must(t, client.ChangePassword(ctx, dave, "first-password", "second-password"))

	identity, err := client.Authenticate(ctx, dave, "second-password")
	must(t, err)

	if identity.Pool != "pvmss-dave" {
		t.Errorf("dave's pool = %q", identity.Pool)
	}

	blocked, err := client.SelfServiceBlocked(ctx, pvemock.UserAdmin)
	must(t, err)

	owners, err := client.PoolOwners(ctx)
	must(t, err)

	if !blocked || !slices.Equal(owners["pvmss-dave"], []string{dave}) {
		t.Errorf("admin blocked %v, owners %v", blocked, owners)
	}

	wantRejection(t, client.DeletePool(ctx, pvemock.PoolAlice), "is not empty")
	must(t, client.DeletePool(ctx, "pvmss-dave"))
	must(t, client.DeleteUser(ctx, dave))
}

func TestSecondFactor(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()
	secret := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))

	code, err := pvemock.TOTPCode(secret, time.Now())
	must(t, err)

	if _, err := client.EnrollTOTP(ctx, pvemock.UserAlice, pvemock.PasswordAlice, secret, "000000x"); !errors.Is(err, cluster.ErrInvalidTOTPCode) {
		t.Errorf("wrong code = %v", err)
	}

	keys, err := client.EnrollTOTP(ctx, pvemock.UserAlice, pvemock.PasswordAlice, secret, code)
	must(t, err)

	if len(keys) != 10 {
		t.Fatalf("%d recovery keys, want 10", len(keys))
	}

	_, err = client.Authenticate(ctx, pvemock.UserAlice, pvemock.PasswordAlice)

	challenge, ok := errors.AsType[*cluster.TOTPChallengeError](err)
	if !ok {
		t.Fatalf("login error = %v, want a TOTP challenge", err)
	}

	identity, err := client.VerifyTOTP(ctx, challenge, code)
	must(t, err)

	if identity.Pool != pvemock.PoolAlice {
		t.Errorf("identity = %+v", identity)
	}

	if _, err := client.GenerateRecoveryKeys(ctx, pvemock.UserAlice, pvemock.PasswordAlice, keys[0]); err != nil {
		t.Errorf("recovery key refused: %v", err)
	}

	must(t, client.ResetTOTP(ctx, pvemock.UserAdmin, pvemock.PasswordAdmin, "", pvemock.UserAlice))

	if enabled, err := client.HasTOTP(ctx, pvemock.UserAlice); err != nil || enabled {
		t.Errorf("after reset: enabled %v, error %v", enabled, err)
	}
}

// TestTOTPCode uses the SHA-1 vector of RFC 6238, appendix B, cut to six digits.
func TestTOTPCode(t *testing.T) {
	t.Parallel()

	code, err := pvemock.TOTPCode(base32.StdEncoding.EncodeToString([]byte("12345678901234567890")), time.Unix(59, 0))
	if err != nil || code != "287082" {
		t.Errorf("code = %q, %v, want 287082", code, err)
	}
}

func TestOpenID(t *testing.T) {
	t.Parallel()

	_, client := connect(t)
	ctx := t.Context()

	target, state, err := client.OpenIDAuthURL(ctx, "zitadel", "https://pvmss.example/callback")
	must(t, err)

	parsed, err := url.Parse(target)
	must(t, err)

	identity, err := client.OpenIDLogin(ctx, parsed.Query().Get("code"), state, "https://pvmss.example/callback")
	must(t, err)

	if identity.Username != pvemock.UserAlice || identity.Pool != pvemock.PoolAlice {
		t.Errorf("identity = %+v", identity)
	}

	if _, err := client.OpenIDLogin(ctx, pvemock.OpenIDCode, state, ""); !errors.Is(err, cluster.ErrNotFound) {
		t.Errorf("replayed state = %v", err)
	}
}

func TestVNCConsole(t *testing.T) {
	t.Parallel()

	_, client := connect(t)

	ticket, err := client.GetVNCTicket(t.Context(), "", 100, node)
	must(t, err)

	browser, server := net.Pipe()
	defer func() { _ = browser.Close() }()

	go func() { _ = client.RelayConsole(context.WithoutCancel(t.Context()), "", 100, ticket, server) }()

	must(t, browser.SetDeadline(time.Now().Add(10*time.Second)))

	read := func(size int) []byte {
		data := make([]byte, size)
		_, err := io.ReadFull(browser, data)
		must(t, err)

		return data
	}
	write := func(data string) {
		_, err := io.WriteString(browser, data)
		must(t, err)
	}

	read(12)
	write("RFB 003.008\n")
	read(2)
	write("\x01")
	read(4)
	write("\x01")

	if init := read(24 + len("PVMSS mock console")); string(init[24:]) != "PVMSS mock console" {
		t.Errorf("server init = %q", init)
	}

	read(8 + len("hello from the mock console"))
	write("\x03\x00\x00\x00\x00\x00\x02\x80\x01\xe0")

	if update := read(16 + 640*480*4); update[3] != 1 || update[16] != 255 {
		t.Errorf("framebuffer update starts with %v", update[:20])
	}
}

// TestSerialConsole talks to the websocket directly: Proxmox answers with
// binary frames and raw output, whatever the client sends.
func TestSerialConsole(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(pvemock.New(pvemock.Demo()))
	t.Cleanup(server.Close)

	client := proxmoxClient(t, server.URL)

	ticket, err := client.GetTermProxy(t.Context(), "", 100, node)
	must(t, err)

	target := server.URL + "/api2/json/nodes/" + node + "/qemu/100/vncwebsocket?" +
		url.Values{"port": {"5900"}, "vncticket": {ticket.Ticket}}.Encode()
	header := http.Header{"Authorization": {"PVEAPIToken=" + pvemock.TokenID + "=" + pvemock.TokenSecret}}

	conn, _, err := websocket.Dial(t.Context(), target, &websocket.DialOptions{HTTPHeader: header}) //nolint:bodyclose // the library owns the body
	must(t, err)

	stream := websocket.NetConn(t.Context(), conn, websocket.MessageBinary)
	defer func() { _ = stream.Close() }()

	_, err = io.WriteString(stream, pvemock.TokenID+":"+ticket.Ticket+"\n1:80:24:20:5:hello")
	must(t, err)

	reply := make([]byte, len("OKhello"))
	_, err = io.ReadFull(stream, reply)
	must(t, err)

	if string(reply) != "OKhello" {
		t.Errorf("reply = %q", reply)
	}

	if _, err := client.GetTermProxy(t.Context(), "", 101, node); err == nil {
		t.Error("termproxy opened without a serial port")
	}
}

func TestFaultInjection(t *testing.T) {
	t.Parallel()

	mock, client := connect(t)
	ctx := t.Context()

	mock.Fail(http.MethodPut, "/nodes/"+node+"/qemu/104/config", http.StatusForbidden, "Permission check failed", 1)
	wantRejection(t, client.SetTags(ctx, node, 104, []string{"x"}), "Permission check failed")
	must(t, client.SetTags(ctx, node, 104, []string{"x"}))

	mock.FailNextTask("storage is full")

	upid, err := client.CreateVM(ctx, cluster.VMSpec{VMID: 400, Node: node, Name: "doomed", Sockets: 1, CPUCores: 1, MemoryMB: 512})
	must(t, err)

	status, err := client.TaskStatus(ctx, upid)
	must(t, err)

	if status.State != cluster.TaskError || status.ExitMessage != "storage is full" {
		t.Errorf("status = %+v", status)
	}

	if ids, err := client.UsedVMIDs(ctx); err != nil || slices.Contains(ids, 400) {
		t.Errorf("the failed VM is still there: %v, %v", ids, err)
	}

	first := mock.Requests()[0]
	if first.Method != http.MethodPut || first.Form.Get("tags") != "x" {
		t.Errorf("first request = %+v", first)
	}
}

func TestStrictParametersAndAuthentication(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(pvemock.New(pvemock.Demo()))
	t.Cleanup(server.Close)

	token := "PVEAPIToken=" + pvemock.TokenID + "=" + pvemock.TokenSecret

	for _, test := range []struct {
		name, path, token string
		want              int
	}{
		{"no token", "/version", "", http.StatusUnauthorized},
		{"wrong token", "/version", token + "x", http.StatusUnauthorized},
		{"unknown parameter", "/version?verbose=1", token, http.StatusBadRequest},
		{"unknown path", "/nope", token, http.StatusNotImplemented},
		{"unknown guest", "/nodes/" + node + "/qemu/999/config", token, http.StatusInternalServerError},
		{"offline node", "/nodes/" + pvemock.Node03 + "/status", token, 595},
	} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api2/json"+test.path, nil)
		must(t, err)
		request.Header.Set("Authorization", test.token)

		response, err := server.Client().Do(request)
		must(t, err)
		must(t, response.Body.Close())

		if response.StatusCode != test.want {
			t.Errorf("%s: HTTP %d, want %d", test.name, response.StatusCode, test.want)
		}
	}
}
