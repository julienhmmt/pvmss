package pvemock

import (
	"cmp"
	"crypto/sha1" //nolint:gosec // Proxmox's config digest, not a security feature
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	keyCDROM   = "ide2"
	keyMemory  = "memory"
	keySockets = "sockets"
	keyCores   = "cores"
	keyName    = "name"
	keyTags    = "tags"
	keyAgent   = "agent"
	keyMeta    = "meta"
	keySMBIOS  = "smbios1"
)

// Guest is one QEMU guest. Config holds the raw Proxmox configuration, as written in the .conf file.
type Guest struct {
	VMID      int
	Node      string
	Pool      string
	Lock      string
	Template  bool
	Running   bool
	Paused    bool
	Started   time.Time
	Config    map[string]string
	Snapshots []Snapshot

	// Idle keeps the load low, so PVMSS suggests a smaller size.
	Idle bool

	base int // template whose disks this linked clone shares, or 0
}

// destroyedGuest is the last guest destroyed under a VMID. Proxmox keeps the
// metrics by VMID, so the next guest that takes the number shows them.
type destroyedGuest struct {
	guest *Guest
	at    time.Time
}

// Snapshot is a saved guest configuration.
type Snapshot struct {
	Name, Description, Parent string
	Time                      time.Time
	VMState                   bool
	Config                    map[string]string
}

var (
	diskKey      = regexp.MustCompile(`^(scsi|virtio|sata|ide|efidisk|tpmstate)\d+$`)
	netKey       = regexp.MustCompile(`^net\d+$`)
	netModel     = regexp.MustCompile(`^(virtio|e1000e?|rtl8139|vmxnet3)(=.*)?$`)
	macAddress   = regexp.MustCompile(`^(\w+)=[0-9A-Fa-f:]+`)
	diskVolume   = regexp.MustCompile(`vm-\d+-(disk-\d+|cloudinit)`)
	imageFile    = regexp.MustCompile(`^[a-zA-Z0-9_.-]+\.(ova|qcow2|raw|vmdk)$`)
	importFrom   = regexp.MustCompile(`,import-from=([^:,]+):import/([^,]+)`)
	dnsName      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	formatOption = regexp.MustCompile(`,format=(\w+)`)
	diskSize     = regexp.MustCompile(`size=(\d+)([KMGT])`)
	resizeValue  = regexp.MustCompile(`^(\+?)(\d+)G$`)
)

func (g *Guest) number(key string, fallback int) int {
	if value, err := strconv.Atoi(g.Config[key]); err == nil {
		return value
	}

	return fallback
}

func (g *Guest) cpus() int     { return g.number(keySockets, 1) * g.number(keyCores, 1) }
func (g *Guest) memory() int64 { return int64(g.number(keyMemory, 512)) * bytesPerMB }

func (g *Guest) state() string {
	switch {
	case !g.Running:
		return statusStopped
	case g.Paused:
		return "paused"
	default:
		return statusRunning
	}
}

func (g *Guest) start()                             { g.Running, g.Paused, g.Started = true, false, time.Now() }
func (g *Guest) stop()                              { g.Running, g.Paused = false, false }
func (g *Guest) uptime(now time.Time) time.Duration { return now.Sub(g.Started) }

// bootDiskBytes is what Proxmox reports as maxdisk: the size of the boot disk.
func (g *Guest) bootDiskBytes() int64 {
	_, order, _ := strings.Cut(g.Config["boot"], "order=")

	keys := append(strings.Split(order, ";"), "scsi0", "virtio0", "sata0", "ide0")
	for _, key := range keys {
		if key != keyCDROM && g.Config[key] != "" {
			return sizeOf(g.Config[key])
		}
	}

	return 0
}

func sizeOf(value string) int64 {
	match := diskSize.FindStringSubmatch(value)
	if match == nil {
		return 0
	}

	size, _ := strconv.ParseInt(match[1], 10, 64)

	return size << map[string]int{"K": 10, "M": 20, "G": 30, "T": 40}[match[2]]
}

// load gives each running guest its own smooth, repeatable activity between 0 and 1.
func (g *Guest) load(at time.Time) float64 {
	if g.Idle {
		return 0.1
	}

	return (math.Sin(float64(g.VMID%97)+float64(at.Unix())/360) + 1) / 2
}

func (g *Guest) resourceRow(now time.Time) map[string]any {
	row := map[string]any{
		"type": "qemu", "id": "qemu/" + strconv.Itoa(g.VMID), "vmid": g.VMID, "node": g.Node, "name": g.Config[keyName],
		"status": g.state(), "template": flag(g.Template), "maxcpu": g.cpus(), "maxmem": g.memory(), "maxdisk": g.bootDiskBytes(),
		"cpu": 0, "mem": 0, "disk": 0, "uptime": 0,
	}
	if g.Pool != "" {
		row["pool"] = g.Pool
	}

	if g.Config[keyTags] != "" {
		row[keyTags] = g.Config[keyTags]
	}

	if g.Lock != "" {
		row["lock"] = g.Lock
	}

	if g.Running {
		row["cpu"], row["mem"], row["uptime"] = g.load(now)*0.7, g.usedMemory(now), int64(g.uptime(now).Seconds())
	}

	return row
}

func (g *Guest) usedMemory(at time.Time) int64 {
	return int64(float64(g.memory()) * (0.3 + g.load(at)*0.4))
}

func (g *Guest) checkLock() error {
	if g.Lock != "" {
		return dief("VM is locked (%s)", g.Lock)
	}

	return nil
}

// guest returns the guest of the request path. Like Proxmox, an unknown one is a 500, not a 404.
func (s *Server) guest(c call) (*Guest, error) {
	node, err := s.onlineNode(c)
	if err != nil {
		return nil, err
	}

	vmid, err := strconv.Atoi(c.PathValue("vmid"))
	if err != nil {
		return nil, badParam("vmid", "type check ('integer') failed - got '"+c.PathValue("vmid")+"'")
	}

	g := s.data.Guests[vmid]
	if g == nil || g.Node != node.Name {
		return nil, dief("Configuration file 'nodes/%s/qemu-server/%d.conf' does not exist", node.Name, vmid)
	}

	return g, nil
}

// onGuest adapts a handler that works on the guest of the request path.
func (s *Server) onGuest(fn func(c call, g *Guest) (any, error)) handler {
	return func(c call) (any, error) {
		g, err := s.guest(c)
		if err != nil {
			return nil, err
		}

		return fn(c, g)
	}
}

func configRow(config map[string]string) map[string]any {
	digest := sha1.New() //nolint:gosec // same digest as Proxmox

	row := map[string]any{}

	for _, key := range slices.Sorted(maps.Keys(config)) {
		value := config[key]
		_, _ = fmt.Fprintf(digest, "%s: %s\n", key, value)

		// Proxmox types these two as integers and the rest as strings.
		if number, err := strconv.Atoi(value); err == nil && (key == keySockets || key == keyCores) {
			row[key] = number
		} else {
			row[key] = value
		}
	}

	row["digest"] = hex.EncodeToString(digest.Sum(nil))

	return row
}

func (s *Server) getConfig(_ call, g *Guest) (any, error) {
	row := configRow(g.Config)
	if _, ok := row["cipassword"]; ok {
		row["cipassword"] = "**********"
	}

	if g.Template {
		row["template"] = 1
	}

	if g.Lock != "" {
		row["lock"] = g.Lock
	}

	return row, nil
}

func (s *Server) updateConfig(c call, g *Guest) (any, error) {
	if err := g.checkLock(); err != nil {
		return nil, err
	}

	config := maps.Clone(g.Config)
	if err := s.applyConfig(g, config, c.Form); err != nil {
		return nil, err
	}

	for key := range strings.SplitSeq(c.Form.Get("delete"), ",") {
		delete(config, key)
	}

	g.Config = config

	return nil, nil
}

// applyConfig writes the configuration keys of form into config, allocating new disks.
func (s *Server) applyConfig(g *Guest, config map[string]string, form url.Values) error {
	for _, key := range slices.Sorted(maps.Keys(form)) {
		value := form.Get(key)

		if !configKey.MatchString(key) {
			continue
		}

		switch {
		case key == keyName && !dnsName.MatchString(value):
			return badParam(key, "invalid format - value does not look like a valid DNS name")
		case diskKey.MatchString(key):
			disk, err := s.diskValue(g, config, key, value)
			if err != nil {
				return err
			}

			value = disk
		case netKey.MatchString(key):
			value = withMAC(value)
		}

		config[key] = value
	}

	return nil
}

func newMAC() string {
	h := strings.ToUpper(randomHex(3))

	return "BC:24:11:" + h[:2] + ":" + h[2:4] + ":" + h[4:]
}

// withMAC gives a network card a MAC address when the caller left it out.
func withMAC(value string) string {
	parts := strings.Split(value, ",")
	for i, part := range parts {
		if netModel.MatchString(part) && !strings.Contains(part, "=") {
			parts[i] = part + "=" + newMAC()
		}
	}

	return strings.Join(parts, ",")
}

// diskValue turns "storage:32,opts" into the volume Proxmox would allocate and checks existing volumes.
func (s *Server) diskValue(g *Guest, config map[string]string, key, value string) (string, error) {
	volume, options, _ := strings.Cut(value, ",")
	if volume == "none" || volume == "cdrom" {
		return value, nil
	}

	name, rest, ok := strings.Cut(volume, ":")
	if !ok {
		return "", badParam(key, "invalid format - unable to parse volume ID '"+volume+"'")
	}

	storage := s.storage(g.Node, name)
	if storage == nil {
		return "", dief("storage '%s' is not available on node '%s'", name, g.Node)
	}

	if file, isISO := strings.CutPrefix(rest, "iso/"); isISO {
		size, exists := storage.ISOs[file]
		if !exists {
			return "", dief("volume '%s' does not exist", volume)
		}

		return joinOptions(volume, options, fmt.Sprintf("size=%dK", size/1024)), nil
	}

	if strings.Trim(rest, "0123456789") != "" {
		return value, nil // an existing volume
	}

	return s.newVolume(g, storage, config, key, rest, options)
}

// newVolume allocates a disk of size GB, or copies the cloud image named by import-from.
func (s *Server) newVolume(g *Guest, storage *Storage, config map[string]string, key, size, options string) (string, error) {
	if !storage.holds("images") {
		return "", dief("storage '%s' does not support content-type 'images'", storage.Name)
	}

	text := "size=" + size + "G"
	if key == "efidisk0" || key == "tpmstate0" {
		text = "size=4M"
	}

	if match := importFrom.FindStringSubmatch("," + options); match != nil {
		if source := s.storage(g.Node, match[1]); source == nil || source.Images[match[2]] == 0 || size != "0" {
			return "", badParam(key, "unable to import '"+match[2]+"'")
		}

		options, text = strings.TrimPrefix(strings.Replace(","+options, match[0], "", 1), ","), "size=3G"
	}

	format := ""
	if match := formatOption.FindStringSubmatch("," + options); match != nil {
		format = match[1]
		options = strings.TrimPrefix(strings.Replace(","+options, match[0], "", 1), ",")
	}

	if format == "qcow2" && !storage.fileBased() {
		return "", dief("unsupported format '%s' for storage '%s'", format, storage.Name)
	}

	return joinOptions(storage.volume(g.VMID, freeDiskIndex(g.VMID, config), format), options, text), nil
}

func joinOptions(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), ",")
}

// volume names a disk the way the storage type does: a file with an extension, or a block volume.
func (st *Storage) volume(vmid, index int, format string) string {
	if st.fileBased() {
		return fmt.Sprintf("%s:%d/vm-%d-disk-%d.%s", st.Name, vmid, vmid, index, cmp.Or(format, "raw"))
	}

	return fmt.Sprintf("%s:vm-%d-disk-%d", st.Name, vmid, index)
}

func (st *Storage) fileBased() bool {
	return slices.Contains([]string{"dir", "nfs", "cifs", "cephfs"}, st.Type)
}

func freeDiskIndex(vmid int, config map[string]string) int {
	for index := 0; ; index++ {
		name := regexp.MustCompile(fmt.Sprintf(`vm-%d-disk-%d\b`, vmid, index))

		if !slices.ContainsFunc(slices.Collect(maps.Values(config)), name.MatchString) {
			return index
		}
	}
}

func (s *Server) resizeDisk(c call, g *Guest) (any, error) {
	if err := g.checkLock(); err != nil {
		return nil, err
	}

	key, match := c.Form.Get("disk"), resizeValue.FindStringSubmatch(c.Form.Get("size"))
	if match == nil {
		return nil, badParam("size", "value does not match the regex pattern")
	}

	value := g.Config[key]
	if !diskKey.MatchString(key) || value == "" {
		return nil, dief("disk '%s' does not exist", key)
	}

	wanted, _ := strconv.ParseInt(match[2], 10, 64)
	if match[1] == "+" {
		wanted += sizeOf(value) / bytesPerGB
	}

	if wanted*bytesPerGB < sizeOf(value) {
		return nil, dief("shrinking disks is not supported")
	}

	return s.startTask(c, g.Node, "resize", g.VMID, "", func() {
		g.Config[key] = diskSize.ReplaceAllString(g.Config[key], fmt.Sprintf("size=%dG", wanted))
	}, nil), nil
}

func (s *Server) unlinkDisk(c call, g *Guest) (any, error) {
	if err := g.checkLock(); err != nil {
		return nil, err
	}

	keys := strings.Split(c.Form.Get("idlist"), ",")
	for _, key := range keys {
		if !diskKey.MatchString(key) || g.Config[key] == "" {
			return nil, dief("disk '%s' does not exist", key)
		}
	}

	for _, key := range keys {
		delete(g.Config, key)
	}

	return nil, nil
}

func (s *Server) currentStatus(_ call, g *Guest) (any, error) {
	now := time.Now()
	row := map[string]any{
		"vmid": g.VMID, "name": g.Config[keyName], "status": statusStopped, "qmpstatus": g.state(), "cpus": g.cpus(),
		"maxmem": g.memory(), "maxdisk": g.bootDiskBytes(), "cpu": 0, "mem": 0, "disk": 0, "uptime": 0,
		"netin": 0, "netout": 0, "diskread": 0, "diskwrite": 0, "ha": map[string]any{"managed": 0},
	}

	if g.Lock != "" {
		row["lock"] = g.Lock
	}

	if g.Running {
		seconds := g.uptime(now).Seconds()
		row["status"], row["uptime"], row["pid"] = statusRunning, int64(seconds), 10000+g.VMID
		row["cpu"], row["mem"] = g.load(now)*0.7, g.usedMemory(now)
		// Counters only grow until the guest stops, as on a real node.
		row["netin"], row["netout"] = int64(seconds*250_000), int64(seconds*125_000)
		row["diskread"], row["diskwrite"] = int64(seconds*1_000_000), int64(seconds*500_000)
	}

	return row, nil
}

func (s *Server) metrics(c call, g *Guest) (any, error) {
	steps := map[string]time.Duration{
		"hour": time.Minute, "day": time.Minute, "week": 30 * time.Minute, "month": 30 * time.Minute, "year": 6 * time.Hour,
	}

	step, ok := steps[c.Form.Get("timeframe")]
	if !ok {
		return nil, badParam("timeframe", "value '"+c.Form.Get("timeframe")+"' does not have a value in the enumeration 'hour, day, week, month, year'")
	}

	points := map[string]int{"hour": 60, "day": 1440, "week": 336, "month": 1440, "year": 1460}[c.Form.Get("timeframe")]
	maximum := c.Form.Get("cf") == "MAX"

	rows := make([]map[string]any, points)
	end := time.Now().Truncate(step)

	for i := range rows {
		at := end.Add(-step * time.Duration(points-1-i))
		rows[i] = map[string]any{"time": at.Unix(), "maxmem": g.memory(), "maxcpu": g.cpus()}

		source := g
		if past, ok := s.destroyed[g.VMID]; ok && at.Before(past.at) {
			source = past.guest
		}

		// Proxmox leaves the values out while the guest is down.
		if (g.Running && !at.Before(g.Started)) || source != g {
			load := source.load(at)

			if maximum {
				for offset := time.Minute; offset < step; offset += time.Minute {
					load = max(load, source.load(at.Add(-offset)))
				}
			}

			rows[i]["memhost"] = source.memory()
			rows[i]["cpu"], rows[i]["mem"] = load*0.7, int64(float64(source.memory())*(0.3+load*0.4))
			rows[i]["netin"], rows[i]["netout"] = load*500_000, load*250_000
			rows[i]["diskread"], rows[i]["diskwrite"] = load*2_000_000, load*1_000_000
		}
	}

	return rows, nil
}

// guestInterfaces answers for the QEMU guest agent.
func (s *Server) guestInterfaces(_ call, g *Guest) (any, error) {
	if !g.Running {
		return nil, dief("VM %d is not running", g.VMID)
	}

	if !strings.HasPrefix(strings.TrimPrefix(g.Config[keyAgent], "enabled="), "1") {
		return nil, dief("No QEMU guest agent configured")
	}

	address := func(ip string, prefix int) []map[string]any {
		return []map[string]any{{"ip-address": ip, "ip-address-type": "ipv4", "prefix": prefix}}
	}
	result := []map[string]any{{"name": "lo", "hardware-address": "00:00:00:00:00:00", "ip-addresses": address("127.0.0.1", 8)}}

	for index := range 32 {
		_, mac, ok := strings.Cut(strings.Split(g.Config[fmt.Sprintf("net%d", index)], ",")[0], "=")
		if !ok {
			continue
		}

		result = append(result, map[string]any{
			"name": fmt.Sprintf("eth%d", index), "hardware-address": strings.ToLower(mac),
			"ip-addresses": address(fmt.Sprintf("10.10.%d.%d", g.VMID%250, 10+index), 24),
		})
	}

	return map[string]any{"result": result}, nil
}

func missing(param string) error {
	return badParam(param, "property is missing and it is not optional")
}

func parseVMID(c call, param string) (int, error) {
	if !c.Form.Has(param) {
		return 0, missing(param)
	}

	vmid, err := strconv.Atoi(c.Form.Get(param))
	if err != nil || vmid < 100 {
		return 0, &apiError{status: http.StatusBadRequest, message: "Parameter verification failed.", fields: map[string]string{param: "invalid format - value does not look like a valid VM ID"}}
	}

	return vmid, nil
}
