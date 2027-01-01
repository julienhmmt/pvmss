package pvemock

import (
	"crypto/rand"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"
)

// Accounts and identifiers of the built-in datasets. The passwords are public test values.
const (
	UserAlice = "alice@pve"
	UserBob   = "bob@pve"
	UserAdmin = "admin@pve"

	PasswordAlice = "pvmss-alice" //nolint:gosec // public credential of a test server
	PasswordBob   = "pvmss-bob"   //nolint:gosec // public credential of a test server
	PasswordAdmin = "pvmss-admin" //nolint:gosec // public credential of a test server

	PoolAlice  = "pvmss-alice"
	PoolBob    = "pvmss-bob"
	PoolCarol  = "pvmss-carol"
	PoolShared = "infra-shared"

	Node01 = "pve-node-01"
	Node02 = "pve-node-02"
	Node03 = "pve-node-03" // offline

	StorageLocal    = "local"
	StorageLocalLVM = "local-lvm"
	StorageCeph     = "ceph-data"
	StorageImages   = "nfs-images"

	// Version is the Proxmox VE version the cluster reports.
	Version = "9.1.4"
	// CreationTime is when the seeded guests were created, in Unix seconds.
	CreationTime = 1700000000

	// OpenIDCode is the only authorization code the OpenID realm accepts.
	OpenIDCode = "pvemock-oidc-code"

	// userRole is the role PVMSS creates and grants on the pools it manages.
	userRole = "PVMSSUser"
)

// Dataset is the content of one mock cluster. Tests may change it before calling New.
type Dataset struct {
	Name       string
	Zone       string // SDN Simple zone holding the VNet bridges, empty for none
	Nodes      []Node
	Storages   []Storage
	Guests     map[int]*Guest
	Users      map[string]*User
	Realms     map[string]string // realm -> type
	Roles      map[string]string // role -> comma-separated privileges
	Pools      map[string]string // pool -> comment
	ACL        []ACL
	OpenIDUser string // account an OpenID login opens
}

// Node is one cluster member.
type Node struct {
	Name                               string
	Offline                            bool
	CPUs                               int
	CPUUsage                           float64
	Memory, MemoryUsed, Disk, DiskUsed int64
	Bridges                            []Bridge
}

// Bridge is a network bridge of a node.
type Bridge struct{ Name, Type, Comment string }

// Storage is one storage seen from one node.
type Storage struct {
	Name, Node, Type, Content string
	Shared                    bool
	Total, Used               int64
	ISOs                      map[string]int64 // file name -> bytes
	Images                    map[string]int64 // cloud images, file name -> bytes
}

// User is a Proxmox account.
type User struct {
	Password string
	Disabled bool

	totpSecret string
	recovery   []string
}

// ACL grants Role to User on Path.
type ACL struct{ Path, User, Role string }

// Demo returns the main dataset: three nodes, one of them offline, 25 guests and 2 templates.
func Demo() Dataset {
	data := base("pve-alpha")
	data.Nodes = []Node{
		{
			Name: Node01, CPUs: 32, CPUUsage: 0.42, Memory: 128 * bytesPerGB, MemoryUsed: 64 * bytesPerGB, Disk: 100 * bytesPerGB, DiskUsed: 40 * bytesPerGB,
			Bridges: []Bridge{{Name: "vmbr0"}, {Name: "vmbr1"}, {Name: "ovs0", Type: "OVSBridge"}, {Name: "labnet", Type: "vnet", Comment: "Lab"}},
		},
		{
			Name: Node02, CPUs: 16, CPUUsage: 0.15, Memory: 64 * bytesPerGB, MemoryUsed: 16 * bytesPerGB, Disk: 100 * bytesPerGB, DiskUsed: 20 * bytesPerGB,
			Bridges: []Bridge{{Name: "vmbr0"}, {Name: "vmbr2", Comment: "guest VLAN"}},
		},
		{Name: Node03, Offline: true, CPUs: 16, Memory: 64 * bytesPerGB, Disk: 100 * bytesPerGB},
	}
	// One file set for all: every node sees the same files.
	sharedImages := map[string]int64{"ubuntu-24.04-server-cloudimg-amd64.qcow2": 612368384}
	data.Storages = append(sharedStorages(Node01, Node02),
		Storage{Name: StorageImages, Node: Node01, Type: "nfs", Content: "import", Shared: true, Total: 1024 * bytesPerGB, Used: 12 * bytesPerGB, Images: sharedImages},
		Storage{Name: StorageImages, Node: Node02, Type: "nfs", Content: "import", Shared: true, Total: 1024 * bytesPerGB, Used: 12 * bytesPerGB, Images: sharedImages},
		Storage{Name: StorageImages, Node: Node03, Type: "nfs", Content: "import", Shared: true, Total: 1024 * bytesPerGB, Used: 12 * bytesPerGB, Images: sharedImages},
		Storage{Name: "backup-nfs", Node: Node03, Type: "nfs", Content: "backup", Shared: true, Total: 5120 * bytesPerGB, Used: 1024 * bytesPerGB},
		Storage{Name: "pbs-backup", Node: Node03, Type: "pbs", Content: "backup", Shared: true, Total: 8192 * bytesPerGB, Used: 2048 * bytesPerGB},
	)

	seedGuests(&data, demoGuests)
	seedTemplates(&data)
	// dev-01 has run idle for a month: the one machine with a size suggestion.
	data.Guests[123].Idle, data.Guests[123].Started = true, time.Now().Add(-30*day)
	delete(data.Guests[102].Config, "net0") // a running guest with no address to report

	return data
}

// Private returns a single-node cluster with a Simple zone of prepared VNets,
// the only shape on which PVMSS offers private networks.
func Private() Dataset {
	data := base("pve-gamma")
	data.Zone = "pvmss"
	data.Nodes = []Node{{
		Name: Node01, CPUs: 16, CPUUsage: 0.1, Memory: 64 * bytesPerGB, MemoryUsed: 8 * bytesPerGB, Disk: 100 * bytesPerGB, DiskUsed: 10 * bytesPerGB,
		Bridges: []Bridge{{Name: "vmbr0"}, {Name: "pnet1", Type: "vnet"}, {Name: "pnet2", Type: "vnet"}},
	}}
	data.Storages = sharedStorages(Node01)

	seedGuests(&data, demoGuests[:3])

	return data
}

// Secondary returns a smaller two-node cluster whose VMIDs overlap with Demo.
func Secondary() Dataset {
	data := base("pve-beta")
	data.Nodes = []Node{
		{
			Name: Node01, CPUs: 24, CPUUsage: 0.31, Memory: 96 * bytesPerGB, MemoryUsed: 32 * bytesPerGB, Disk: 100 * bytesPerGB, DiskUsed: 30 * bytesPerGB,
			Bridges: []Bridge{{Name: "vmbr0"}},
		},
		{
			Name: Node02, CPUs: 16, CPUUsage: 0.18, Memory: 64 * bytesPerGB, MemoryUsed: 16 * bytesPerGB, Disk: 100 * bytesPerGB, DiskUsed: 20 * bytesPerGB,
			Bridges: []Bridge{{Name: "vmbr0"}},
		},
	}
	data.Storages = sharedStorages(Node01, Node02)

	seedGuests(&data, demoGuests[:18])

	for _, guest := range data.Guests {
		if guest.Node == Node03 { // this cluster has two nodes
			guest.Node = Node02
		}
	}

	moved := data.Guests[101]
	moved.Node = Node02
	moved.Config[keyName], moved.Config["description"] = "secondary-web-02", "Secondary cluster web server"

	return data
}

func base(name string) Dataset {
	return Dataset{
		Name: name,
		Users: map[string]*User{
			UserAlice: {Password: PasswordAlice}, UserBob: {Password: PasswordBob}, UserAdmin: {Password: PasswordAdmin},
		},
		Realms: map[string]string{"pve": "pve", "pam": "pam", "corp": "ad", "staff": "ldap", "zitadel": "openid"},
		Roles: map[string]string{
			adminRole: "Permissions.Modify,Sys.Audit,VM.Allocate", "PVEAuditor": "VM.Audit,Datastore.Audit",
			userRole: "VM.Audit,VM.Console,VM.PowerMgmt",
		},
		Pools: map[string]string{
			PoolAlice: "Alice's personal pool", PoolBob: "Bob's personal pool", PoolCarol: "Carol's personal pool",
			PoolShared: "Shared infrastructure pool",
		},
		ACL: []ACL{
			{Path: "/", User: UserAdmin, Role: adminRole},
			{Path: "/pool/" + PoolAlice, User: UserAlice, Role: userRole},
			{Path: "/pool/" + PoolBob, User: UserBob, Role: userRole},
		},
		OpenIDUser: UserAlice,
		Guests:     map[int]*Guest{},
	}
}

func sharedStorages(nodes ...string) []Storage {
	// local is not shared: each node has its own images.
	isos := map[string]map[string]int64{
		Node01: {"debian-12-generic-amd64.iso": 691945472, "ubuntu-24.04-server-amd64.iso": 1258291200},
		Node02: {"rocky-9-generic-x86_64.iso": 1476395008},
	}

	images := map[string]map[string]int64{
		Node01: {"debian-13-genericcloud-amd64.qcow2": 339214336},
		Node02: {},
	}

	var storages []Storage

	for _, node := range nodes {
		storages = append(storages,
			Storage{Name: StorageLocal, Node: node, Type: "dir", Content: "images,iso,vztmpl,backup,snippets,import", Total: 2048 * bytesPerGB, Used: 820 * bytesPerGB, ISOs: isos[node], Images: images[node]},
			Storage{Name: StorageLocalLVM, Node: node, Type: "lvmthin", Content: "images,rootdir", Total: 512 * bytesPerGB, Used: 205 * bytesPerGB},
			Storage{Name: StorageCeph, Node: node, Type: "rbd", Content: "images,rootdir", Shared: true, Total: 1024 * bytesPerGB, Used: 307 * bytesPerGB},
		)
	}

	return storages
}

// guestSeed describes one guest: disk sizes are in GB, uptime 0 means stopped.
type guestSeed struct {
	vmid                    int
	name, node, pool, tags  string
	cores, memoryMB, diskGB int
	uptime                  time.Duration
	storage, ostype         string
	extra                   map[string]string
}

const demoSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g alice@laptop"

func cloudInit(ipconfig string) map[string]string {
	return map[string]string{
		"ide3": StorageLocalLVM + ":cloudinit", "ciuser": "debian", "sshkeys": strings.ReplaceAll(demoSSHKey, " ", "%20"),
		"ipconfig0": ipconfig, "nameserver": "10.0.0.1", "searchdomain": "example.internal",
	}
}

func with(config map[string]string, pairs ...string) map[string]string {
	for i := 0; i+1 < len(pairs); i += 2 {
		config[pairs[i]] = pairs[i+1]
	}

	return config
}

const (
	hour    = time.Hour
	day     = 24 * hour
	windows = "win11"
)

var demoGuests = []guestSeed{
	{100, "web-01", Node01, PoolAlice, "pvmss;web", 2, 4096, 32, day, StorageLocalLVM, "", with(cloudInit("ip=dhcp"), "description", "Alice's primary web server")},
	{101, "web-02", Node01, PoolAlice, "pvmss;web", 2, 4096, 32, 0, StorageLocalLVM, "", with(cloudInit("ip=10.0.0.42/24,gw=10.0.0.1"),
		"scsi1", StorageLocalLVM+":vm-101-disk-1,size=10G", keyCDROM, "local:iso/debian-12-generic-amd64.iso,media=cdrom,size=675728K")},
	{102, "db-01", Node01, PoolAlice, "pvmss;db", 4, 8192, 128, 2 * day, StorageCeph, "", with(cloudInit("ip=dhcp"), "description", "Primary database")},
	{103, "cache-01", Node01, PoolBob, "pvmss;cache", 2, 2048, 10, 12 * hour, StorageLocalLVM, "", map[string]string{keyAgent: "0"}},
	{104, "build-01", Node01, PoolBob, "pvmss;ci", 4, 8192, 64, 0, StorageLocalLVM, "", nil},
	{105, "test-01", Node02, PoolBob, "pvmss;ci", 2, 4096, 20, hour, StorageLocalLVM, "", nil},
	{106, "test-02", Node02, PoolBob, "pvmss;ci", 2, 4096, 20, 0, StorageLocalLVM, "", nil},
	{107, "mail-01", Node02, PoolCarol, "pvmss;mail", 2, 4096, 40, 3 * day, StorageCeph, "", nil},
	{108, "proxy-01", Node02, PoolCarol, "pvmss;proxy", 1, 1024, 10, 3 * day, StorageCeph, "", nil},
	{109, "legacy-01", Node02, PoolCarol, "", 4, 8192, 64, 0, StorageLocal, windows, nil},
	{110, "legacy-02", Node02, PoolCarol, "", 4, 8192, 64, 0, StorageLocal, windows, nil},
	{111, "backup-01", Node03, PoolShared, "pvmss;backup", 2, 4096, 1024, 0, StorageCeph, "", nil},
	{112, "monitor-01", Node01, PoolShared, "pvmss;monitoring", 2, 4096, 20, 5 * day, StorageCeph, "", nil},
	{113, "monitor-02", Node01, PoolShared, "pvmss;monitoring", 2, 4096, 20, 5 * day, StorageCeph, "", nil},
	{114, "sandbox-01", Node02, PoolAlice, "pvmss;sandbox", 1, 1024, 5, 0, StorageLocalLVM, windows, nil},
	{115, "sandbox-02", Node02, PoolAlice, "pvmss;sandbox", 1, 1024, 5, 0, StorageLocalLVM, "", nil},
	{116, "app-01", Node01, PoolBob, "pvmss;app", 4, 8192, 40, day, StorageCeph, "", nil},
	{117, "app-02", Node01, PoolBob, "pvmss;app", 4, 8192, 40, day, StorageCeph, "", nil},
	{118, "app-03", Node02, PoolBob, "pvmss;app", 4, 8192, 40, day, StorageCeph, "", nil},
	{119, "queue-01", Node02, PoolCarol, "pvmss;queue", 2, 4096, 20, 2 * day, StorageCeph, "", nil},
	{120, "search-01", Node01, PoolCarol, "pvmss;search", 4, 16384, 128, 4 * day, StorageCeph, "", nil},
	{121, "archive-01", Node03, PoolShared, "", 2, 4096, 512, 0, StorageCeph, "", nil},
	{122, "archive-02", Node03, PoolShared, "", 2, 4096, 512, 0, StorageCeph, "", nil},
	{123, "dev-01", Node01, PoolAlice, "pvmss;dev", 2, 4096, 20, 2 * hour, StorageLocalLVM, "", map[string]string{"description": "Alice's dev box"}},
	{124, "dev-02", Node01, PoolAlice, "pvmss;dev", 2, 4096, 20, 0, StorageLocalLVM, "", nil},
}

func seedGuests(data *Dataset, seeds []guestSeed) {
	for _, seed := range seeds {
		data.Guests[seed.vmid] = seed.guest()
	}

	if paused := data.Guests[113]; paused != nil {
		paused.Paused = true
	}

	// web-02 predates the serial port PVMSS adds to the guests it creates.
	delete(data.Guests[101].Config, "serial0")
}

// metaOf is the property Proxmox writes itself when it creates a guest.
func metaOf(created time.Time) string {
	return registered(fmt.Sprintf("creation-qemu=9.0.2,ctime=%d", created.Unix()), created)
}

// registered gives meta a new identity, as Proxmox 9.2.33 and later does for
// every guest that enters the cluster: rtime in milliseconds and a random uid.
func registered(meta string, at time.Time) string {
	meta, _, _ = strings.Cut(meta, ",rtime=")

	return fmt.Sprintf("%s,rtime=%d,uid=%s", meta, at.UnixMilli(), strings.ToLower(rand.Text()[:20]))
}

// MachineUUID is the SMBIOS UUID of a seeded guest.
func MachineUUID(vmid int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", vmid) }

// newSMBIOS is the smbios1 property Proxmox writes for a new or cloned guest.
func newSMBIOS() string {
	id := make([]byte, 16)
	_, _ = rand.Read(id)

	return fmt.Sprintf("uuid=%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func (seed guestSeed) guest() *Guest {
	ostype := seed.ostype
	if ostype == "" {
		ostype = "l26"
	}

	volume := (&Storage{Name: seed.storage}).volume(seed.vmid, 0, "")
	if seed.storage == StorageLocal {
		volume = fmt.Sprintf("%s:%d/vm-%d-disk-0.qcow2", seed.storage, seed.vmid, seed.vmid)
	}

	config := map[string]string{
		keyName: seed.name, keySockets: "1", keyCores: strconv.Itoa(seed.cores), keyMemory: strconv.Itoa(seed.memoryMB),
		"ostype": ostype, "scsihw": "virtio-scsi-single", "cpu": "x86-64-v2-AES", "serial0": "socket",
		"scsi0": fmt.Sprintf("%s,discard=on,iothread=1,size=%dG", volume, seed.diskGB),
		"net0":  fmt.Sprintf("virtio=BC:24:11:00:%02X:%02X,bridge=vmbr0,firewall=1", seed.vmid>>8, seed.vmid&0xFF),
		"boot":  "order=scsi0", keyAgent: "1", keyMeta: metaOf(time.Unix(CreationTime, 0)), keySMBIOS: "uuid=" + MachineUUID(seed.vmid),
	}
	if seed.tags != "" {
		config[keyTags] = seed.tags
	}

	maps.Copy(config, seed.extra)

	if config["ide3"] != "" {
		config["ide3"] = fmt.Sprintf("%s:vm-%d-cloudinit,media=cdrom", StorageLocalLVM, seed.vmid)
	}

	return &Guest{
		VMID: seed.vmid, Node: seed.node, Pool: seed.pool, Config: config,
		Running: seed.uptime > 0, Started: time.Now().Add(-seed.uptime),
	}
}

// seedTemplates adds one cloud-init image and one plain appliance.
func seedTemplates(data *Dataset) {
	cloud := guestSeed{9000, "debian-12-cloud", Node02, "", "golden;linux", 2, 2048, 8, 0, StorageLocalLVM, "", with(cloudInit("ip=dhcp"),
		"description", "Debian 12 cloud image, cloud-init ready")}.guest()
	appliance := guestSeed{9001, "alpine-appliance", Node02, "", "", 1, 512, 2, 0, StorageLocal, "", nil}.guest()

	for _, template := range []*Guest{cloud, appliance} {
		template.Template = true
		data.Guests[template.VMID] = template
	}
}
