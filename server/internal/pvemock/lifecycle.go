package pvemock

import (
	"cmp"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A migration takes this many times longer than other tasks.
const migrationFactor = 4

func (s *Server) guestRoutes() {
	const guest = "/nodes/{node}/qemu/{vmid}"

	s.handle("POST /nodes/{node}/qemu", s.createGuest, configParams, "vmid", "pool", "start", "storage")
	s.handle("DELETE "+guest, s.onGuest(s.deleteGuest), "purge", "destroy-unreferenced-disks")
	s.handle("GET "+guest+"/config", s.onGuest(s.getConfig), "current", "snapshot")
	s.handle("PUT "+guest+"/config", s.onGuest(s.updateConfig), configParams, "delete", "digest", "force")
	s.handle("PUT "+guest+"/resize", s.onGuest(s.resizeDisk), "disk", "size", "digest")
	s.handle("PUT "+guest+"/unlink", s.onGuest(s.unlinkDisk), "idlist", "force")
	s.handle("GET "+guest+"/status/current", s.onGuest(s.currentStatus))
	s.handle("POST "+guest+"/status/{action}", s.onGuest(s.power), "timeout", "forceStop", "overrule-shutdown", "keepActive")
	s.handle("GET "+guest+"/rrddata", s.onGuest(s.metrics), "timeframe", "cf")
	s.handle("GET "+guest+"/agent/network-get-interfaces", s.onGuest(s.guestInterfaces))
	s.handle("POST "+guest+"/clone", s.onGuest(s.cloneGuest), "newid", keyName, "description", "full", "pool", "storage", "target", "format")
	s.handle("POST "+guest+"/template", s.onGuest(s.convertGuest), "disk")
	s.handle("GET "+guest+"/migrate", s.onGuest(s.migrationCheck), "target")
	s.handle("POST "+guest+"/migrate", s.onGuest(s.migrate), "target", "online", "with-local-disks", "targetstorage")
	s.handle("GET "+guest+"/feature", s.onGuest(s.guestFeature), "feature", "snapname")
	s.handle("GET "+guest+"/snapshot", s.onGuest(s.listSnapshots))
	s.handle("POST "+guest+"/snapshot", s.onGuest(s.createSnapshot), "snapname", "description", "vmstate")
	s.handle("GET "+guest+"/snapshot/{snap}/config", s.onGuest(s.snapshotConfig))
	s.handle("POST "+guest+"/snapshot/{snap}/rollback", s.onGuest(s.rollback), "start")
	s.handle("DELETE "+guest+"/snapshot/{snap}", s.onGuest(s.deleteSnapshot), "force")
}

func (s *Server) checkPool(pool string) error {
	if _, ok := s.data.Pools[pool]; pool != "" && !ok {
		return dief("pool '%s' does not exist", pool)
	}

	return nil
}

func (s *Server) checkFree(vmid int) error {
	if other := s.data.Guests[vmid]; other != nil {
		return dief("unable to create VM %d - VM %d already exists on node '%s'", vmid, vmid, other.Node)
	}

	return nil
}

func (s *Server) createGuest(c call) (any, error) {
	node, err := s.onlineNode(c)
	if err != nil {
		return nil, err
	}

	vmid, err := parseVMID(c, "vmid")
	if err != nil {
		return nil, err
	}

	if err := s.checkFree(vmid); err != nil {
		return nil, err
	}

	if err := s.checkPool(c.Form.Get("pool")); err != nil {
		return nil, err
	}

	g := &Guest{VMID: vmid, Node: node.Name, Pool: c.Form.Get("pool"), Lock: "create", Config: map[string]string{keyMeta: metaOf(time.Now())}}
	if err := s.applyConfig(g, g.Config, c.Form); err != nil {
		return nil, err
	}

	if g.Config[keySMBIOS] == "" {
		g.Config[keySMBIOS] = newSMBIOS()
	}

	s.data.Guests[vmid] = g
	started := c.Form.Get("start") == "1"

	return s.startTask(c, node.Name, "qmcreate", vmid, "", func() {
		g.Lock = ""
		if started {
			g.start()
		}
	}, func() { delete(s.data.Guests, vmid) }), nil
}

func (s *Server) deleteGuest(c call, g *Guest) (any, error) {
	if err := g.checkLock(); err != nil {
		return nil, err
	}

	if g.Running {
		return nil, dief("VM %d is running - destroy failed", g.VMID)
	}

	failure := ""

	for _, clone := range s.data.Guests {
		if clone.base == g.VMID {
			failure = "base volume '" + g.Config["scsi0"] + "' is still in use by linked cloned"
		}
	}

	return s.startTask(c, g.Node, "qmdestroy", g.VMID, failure, func() {
		delete(s.data.Guests, g.VMID)
		s.destroyed[g.VMID] = destroyedGuest{guest: g, at: time.Now()}
	}, nil), nil
}

// power starts the worker of a status action. As in Proxmox, some refusals are
// immediate and others only show up as a failed task.
func (s *Server) power(c call, g *Guest) (any, error) {
	action := c.PathValue("action")
	effect, failure := g.stop, ""

	switch action {
	case "start":
		effect = g.start

		switch {
		case g.Template:
			return nil, dief("you can't start a vm if it's a template")
		case g.Running:
			failure = "VM " + strconv.Itoa(g.VMID) + " already running"
		}
	case "stop", "shutdown":
	case "reset", "suspend", "resume", "reboot":
		if !g.Running {
			return nil, dief("VM %d not running", g.VMID)
		}

		effect = map[string]func(){
			"reset": g.start, "reboot": g.start,
			"suspend": func() { g.Paused = true }, "resume": func() { g.Paused = false },
		}[action]
	default:
		return nil, failf(http.StatusNotImplemented, "Method 'POST %s' not implemented", c.URL.Path)
	}

	if err := g.checkLock(); err != nil {
		failure = err.Error()
	}

	return s.startTask(c, g.Node, "qm"+action, g.VMID, failure, effect, nil), nil
}

func (s *Server) convertGuest(c call, g *Guest) (any, error) {
	if err := g.checkLock(); err != nil {
		return nil, err
	}

	switch {
	case g.Template:
		return nil, dief("you can't convert a template to a template")
	case g.Running:
		return nil, dief("you can't convert a VM to template if VM is running")
	case len(g.Snapshots) > 0:
		return nil, dief("unable to create template, because VM contains snapshots")
	}

	return s.startTask(c, g.Node, "qmtemplate", g.VMID, "", func() { g.Template = true }, nil), nil
}

func (s *Server) cloneGuest(c call, source *Guest) (any, error) {
	vmid, err := parseVMID(c, "newid")
	if err != nil {
		return nil, err
	}

	if err := s.checkFree(vmid); err != nil {
		return nil, err
	}

	if err := s.checkPool(c.Form.Get("pool")); err != nil {
		return nil, err
	}

	if name := c.Form.Get(keyName); name != "" && !dnsName.MatchString(name) {
		return nil, badParam(keyName, "invalid format - value does not look like a valid DNS name")
	}

	full := c.Form.Get("full") != "0" || !source.Template
	if err := checkLinkedClone(c, full); err != nil {
		return nil, err
	}

	config, err := s.cloneConfig(c, source, vmid)
	if err != nil {
		return nil, err
	}

	g := &Guest{VMID: vmid, Node: source.Node, Pool: c.Form.Get("pool"), Lock: "clone", Config: map[string]string{keyName: config[keyName]}}
	if !full && s.sharesBaseDisks(source) {
		g.base = source.VMID
	}

	s.data.Guests[vmid] = g

	return s.startTask(c, source.Node, "qmclone", source.VMID, "", func() { g.Lock, g.Config = "", config }, func() { delete(s.data.Guests, vmid) }), nil
}

// checkLinkedClone refuses the parameters Proxmox only accepts for a full clone.
func checkLinkedClone(c call, full bool) error {
	for _, param := range []string{"storage", "format"} {
		if !full && c.Form.Has(param) {
			return badParam(param, "parameter '"+param+"' not allowed for linked clones")
		}
	}

	return nil
}

// sharesBaseDisks reports whether linked clones of a template need its disks.
// LVM-thin clones are independent snapshots.
func (s *Server) sharesBaseDisks(template *Guest) bool {
	for name := range template.guestStorages() {
		if storage := s.storage(template.Node, name); storage != nil && storage.Type != "lvmthin" {
			return true
		}
	}

	return false
}

// cloneConfig copies a configuration with new volumes and MAC addresses. As in
// Proxmox, meta is copied too: a clone carries the creation time of its source,
// and only its machine UUID and its registration are new.
func (s *Server) cloneConfig(c call, source *Guest, vmid int) (map[string]string, error) {
	target := c.Form.Get("storage")
	if target != "" && s.storage(source.Node, target) == nil {
		return nil, dief("storage '%s' is not available on node '%s'", target, source.Node)
	}

	config := maps.Clone(source.Config)
	config[keyMeta] = registered(config[keyMeta], time.Now())
	config[keyName] = c.Form.Get(keyName)
	config[keySMBIOS] = newSMBIOS()

	if config[keyName] == "" {
		config[keyName] = "Copy-of-VM-" + source.Config[keyName]
	}

	if c.Form.Has("description") {
		config["description"] = c.Form.Get("description")
	}

	for _, key := range slices.Sorted(maps.Keys(config)) {
		value := config[key]

		switch {
		case netKey.MatchString(key):
			config[key] = withMAC(macAddress.ReplaceAllString(value, "$1"))
		case diskKey.MatchString(key) && diskVolume.MatchString(value):
			config[key] = s.cloneVolume(source.Node, target, c.Form.Get("format"), value, vmid, config)
		}
	}

	return config, nil
}

// cloneVolume names the copy of a disk, on target or on its current storage.
func (s *Server) cloneVolume(node, target, format, value string, vmid int, config map[string]string) string {
	volume, options, _ := strings.Cut(value, ",")
	name, _, _ := strings.Cut(volume, ":")

	if target != "" {
		name = target
	}

	if storage := s.storage(node, name); strings.HasSuffix(volume, "-cloudinit") {
		volume = name + ":vm-" + strconv.Itoa(vmid) + "-cloudinit"
	} else if storage != nil {
		volume = storage.volume(vmid, freeDiskIndex(vmid, config), cmp.Or(format, strings.TrimPrefix(path.Ext(volume), ".")))
	}

	return joinOptions(volume, options)
}

// guestStorages returns the storages holding the disks and ISO images of a guest.
func (g *Guest) guestStorages() map[string][]string {
	storages := map[string][]string{}

	for key, value := range g.Config {
		if volume, _, _ := strings.Cut(value, ","); diskKey.MatchString(key) {
			if name, _, ok := strings.Cut(volume, ":"); ok {
				storages[name] = append(storages[name], volume)
			}
		}
	}

	return storages
}

func (s *Server) localVolumes(g *Guest) []string {
	volumes := []string{}

	for name, volids := range g.guestStorages() {
		if storage := s.storage(g.Node, name); storage != nil && !storage.Shared {
			volumes = append(volumes, volids...)
		}
	}

	slices.Sort(volumes)

	return volumes
}

func (s *Server) migrationCheck(_ call, g *Guest) (any, error) {
	allowed, refused := []string{}, map[string]any{}

	for _, node := range s.data.Nodes {
		if node.Name == g.Node || node.Offline {
			continue
		}

		missing := []string{}

		for name := range g.guestStorages() {
			if s.storage(node.Name, name) == nil {
				missing = append(missing, name)
			}
		}

		slices.Sort(missing)

		if len(missing) > 0 {
			refused[node.Name] = map[string]any{"unavailable_storages": missing}
		} else {
			allowed = append(allowed, node.Name)
		}
	}

	disks := []map[string]any{}
	for _, volid := range s.localVolumes(g) {
		disks = append(disks, map[string]any{"volid": volid, "cdrom": flag(strings.Contains(volid, ":iso/"))})
	}

	resources := []string{}

	for _, key := range slices.Sorted(maps.Keys(g.Config)) {
		if strings.HasPrefix(key, "hostpci") || strings.HasPrefix(key, "usb") {
			resources = append(resources, key)
		}
	}

	return map[string]any{
		"running": flag(g.Running), "allowed_nodes": allowed, "not_allowed_nodes": refused,
		"local_disks": disks, "local_resources": resources, "mapped-resources": []string{},
	}, nil
}

func (s *Server) migrate(c call, g *Guest) (any, error) {
	target := c.Form.Get("target")

	switch index := slices.IndexFunc(s.data.Nodes, func(node Node) bool { return node.Name == target }); {
	case target == g.Node:
		return nil, badParam("target", "target is local node.")
	case index < 0:
		return nil, badParam("target", "no such cluster node '"+target+"'")
	case s.data.Nodes[index].Offline:
		return nil, dief("target node '%s' is offline", target)
	}

	if err := g.checkLock(); err != nil {
		return nil, err
	}

	if g.Running && c.Form.Get("online") != "1" {
		return nil, dief("can't migrate running VM without --online")
	}

	failure := ""
	if g.Running && len(s.localVolumes(g)) > 0 && c.Form.Get("with-local-disks") != "1" {
		failure = "migration aborted: can't live migrate attached local disks without with-local-disks option"
	}

	for name := range g.guestStorages() {
		if s.storage(target, name) == nil {
			failure = "migration aborted: storage '" + name + "' is not available on node '" + target + "'"
		}
	}

	g.Lock = "migrate"

	upid := s.startTask(c, g.Node, "qmigrate", g.VMID, failure,
		func() { g.Lock, g.Node = "", target }, func() { g.Lock = "" })
	s.tasks[upid].due = time.Now().Add(migrationFactor * s.TaskDuration)

	return upid, nil
}

func (g *Guest) snapshot(name string) *Snapshot {
	for i := range g.Snapshots {
		if g.Snapshots[i].Name == name {
			return &g.Snapshots[i]
		}
	}

	return nil
}

func (g *Guest) lastSnapshot() string {
	if len(g.Snapshots) == 0 {
		return ""
	}

	return g.Snapshots[len(g.Snapshots)-1].Name
}

func (snap Snapshot) row() map[string]any {
	row := map[string]any{"name": snap.Name, "description": snap.Description, "snaptime": snap.Time.Unix()}
	if snap.Parent != "" {
		row["parent"] = snap.Parent
	}

	if snap.VMState {
		row["vmstate"] = 1
	}

	return row
}

func (s *Server) listSnapshots(_ call, g *Guest) (any, error) {
	rows := []map[string]any{}
	for _, snap := range g.Snapshots {
		rows = append(rows, snap.row())
	}

	current := map[string]any{"name": "current", "description": "You are here!", "running": flag(g.Running)}
	if parent := g.lastSnapshot(); parent != "" {
		current["parent"] = parent
	}

	return append(rows, current), nil
}

func (s *Server) createSnapshot(c call, g *Guest) (any, error) {
	name := c.Form.Get("snapname")

	switch name {
	case "":
		return nil, missing("snapname")
	case "current", "pending":
		return nil, dief("unable to use snapshot name '%s' (reserved name)", name)
	}

	failure := ""
	if g.snapshot(name) != nil {
		failure = "snapshot name '" + name + "' already used"
	}

	if !s.canSnapshot(g) {
		failure = "snapshot feature is not available"
	}

	if err := g.checkLock(); err != nil {
		failure = err.Error()
	}

	snap := Snapshot{
		Name: name, Description: c.Form.Get("description"), Parent: g.lastSnapshot(), Time: time.Now(),
		VMState: c.Form.Get("vmstate") == "1" && g.Running,
	}

	return s.startTask(c, g.Node, "qmsnapshot", g.VMID, failure, func() {
		snap.Config = maps.Clone(g.Config)
		g.Snapshots = append(g.Snapshots, snap)
	}, nil), nil
}

func (s *Server) snapshotConfig(c call, g *Guest) (any, error) {
	snap := g.snapshot(c.PathValue("snap"))
	if snap == nil {
		return nil, dief("snapshot '%s' does not exist", c.PathValue("snap"))
	}

	row := configRow(snap.Config)
	maps.Copy(row, snap.row())
	row[keyName] = snap.Config[keyName]

	return row, nil
}

// snapshotTask runs effect on an existing snapshot, or fails the task like Proxmox's worker.
func (s *Server) snapshotTask(c call, g *Guest, kind string, effect func(snap *Snapshot)) (any, error) {
	name, failure := c.PathValue("snap"), ""
	if g.snapshot(name) == nil {
		failure = "snapshot '" + name + "' does not exist"
	}

	if err := g.checkLock(); err != nil {
		failure = err.Error()
	}

	return s.startTask(c, g.Node, kind, g.VMID, failure, func() {
		if snap := g.snapshot(name); snap != nil {
			effect(snap)
		}
	}, nil), nil
}

func (s *Server) rollback(c call, g *Guest) (any, error) {
	return s.snapshotTask(c, g, "qmrollback", func(snap *Snapshot) {
		g.Config = maps.Clone(snap.Config)
		g.stop()

		if snap.VMState {
			g.start()
		}
	})
}

func (s *Server) deleteSnapshot(c call, g *Guest) (any, error) {
	return s.snapshotTask(c, g, "qmdelsnapshot", func(snap *Snapshot) {
		name, parent := snap.Name, snap.Parent
		g.Snapshots = slices.DeleteFunc(g.Snapshots, func(other Snapshot) bool { return other.Name == name })

		for i := range g.Snapshots {
			if g.Snapshots[i].Parent == name {
				g.Snapshots[i].Parent = parent
			}
		}
	})
}
