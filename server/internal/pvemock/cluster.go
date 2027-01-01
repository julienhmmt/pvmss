package pvemock

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	version       = Version
	kernel        = "6.17.4-2-pve"
	bytesPerGB    = 1 << 30
	bytesPerMB    = 1 << 20
	contentISO    = "iso"
	contentImport = "import"

	statusRunning = "running"
	statusStopped = "stopped"

	// x86-64-v3 host flags, as /proc/cpuinfo spells them.
	cpuFlags = "fpu cx16 lahf_lm popcnt pni sse4_1 sse4_2 ssse3 aes avx avx2 bmi1 bmi2 f16c fma abm movbe xsave"
)

func (s *Server) clusterRoutes() {
	s.handle("GET /version", func(call) (any, error) {
		return map[string]any{"version": version, "release": "9.1", "repoid": "pvemock"}, nil
	})
	s.handle("GET /cluster/status", s.clusterStatus)
	s.handle("GET /cluster/resources", s.resources, "type")
	s.handle("GET /cluster/nextid", s.nextID, "vmid")
	s.handle("GET /nodes", s.listNodes)
	s.handle("GET /nodes/{node}/status", s.nodeStatus)
	s.handle("GET /nodes/{node}/network", s.nodeNetwork, "type")
	s.handle("GET /nodes/{node}/hardware/pci", s.nodePCI)
	s.handle("GET /nodes/{node}/storage/{storage}/status", s.storageStatus)
	s.handle("GET /nodes/{node}/storage/{storage}/content", s.storageContent, "content", "vmid")
	s.handle("POST /nodes/{node}/storage/{storage}/download-url", s.downloadURL, "content", "filename", "url", "checksum", "checksum-algorithm", "verify-certificates")
	s.handle("GET /nodes/{node}/tasks/{upid}/status", s.taskStatus)
	s.handle("GET /nodes/{node}/tasks/{upid}/log", s.taskLog, "start", "limit")
	s.sdnRoutes()
}

func (s *Server) clusterStatus(call) (any, error) {
	rows := []map[string]any{{"type": "cluster", "id": "cluster", "name": s.data.Name, "nodes": len(s.data.Nodes), "quorate": 1, "version": 4}}
	for i, node := range s.data.Nodes {
		rows = append(rows, map[string]any{
			"type": "node", "id": "node/" + node.Name, "name": node.Name, "nodeid": i + 1,
			"ip": nodeIP(i), "online": flag(!node.Offline), "local": flag(i == 0),
		})
	}

	return rows, nil
}

func nodeIP(index int) string { return "192.0.2." + strconv.Itoa(10+index) }

func nodeState(node Node) string {
	if node.Offline {
		return "offline"
	}

	return "online"
}

func (s *Server) nodeRow(node Node) map[string]any {
	row := map[string]any{
		"type": "node", "id": "node/" + node.Name, "node": node.Name, "status": nodeState(node),
		"maxcpu": node.CPUs, "maxmem": node.Memory, "maxdisk": node.Disk,
	}
	if !node.Offline {
		row["cpu"], row["mem"], row["disk"], row["uptime"] = node.CPUUsage, node.MemoryUsed, node.DiskUsed, 864000
	}

	return row
}

func (s *Server) listNodes(call) (any, error) {
	rows := make([]map[string]any, 0, len(s.data.Nodes))
	for _, node := range s.data.Nodes {
		rows = append(rows, s.nodeRow(node))
	}

	return rows, nil
}

func (s *Server) resources(c call) (any, error) {
	filter := c.Form.Get("type")
	rows := []map[string]any{}

	if filter == "" || filter == "vm" {
		for _, vmid := range slices.Sorted(maps.Keys(s.data.Guests)) {
			g := s.data.Guests[vmid]
			row := g.resourceRow(time.Now())

			if s.nodeOffline(g.Node) {
				row["status"] = "unknown"
			}

			rows = append(rows, row)
		}
	}

	for _, node := range s.data.Nodes {
		if filter == "" || filter == "node" {
			rows = append(rows, s.nodeRow(node))
		}

		if filter == "" || filter == "storage" {
			for _, storage := range s.data.Storages {
				if storage.Node == node.Name {
					rows = append(rows, storageRow(storage, node.Offline))
				}
			}
		}
	}

	return rows, nil
}

func (s *Server) nodeOffline(name string) bool {
	return slices.ContainsFunc(s.data.Nodes, func(node Node) bool { return node.Name == name && node.Offline })
}

func storageRow(storage Storage, offline bool) map[string]any {
	status := "available"
	if offline {
		status = "unknown"
	}

	return map[string]any{
		"type": "storage", "id": "storage/" + storage.Node + "/" + storage.Name, "storage": storage.Name, "node": storage.Node,
		"status": status, "plugintype": storage.Type, "content": storage.Content, "shared": flag(storage.Shared),
		"maxdisk": storage.Total, "disk": storage.Used,
	}
}

func (s *Server) nextID(c call) (any, error) {
	if wanted := c.Form.Get("vmid"); wanted != "" {
		if vmid, err := strconv.Atoi(wanted); err != nil || s.data.Guests[vmid] != nil {
			return nil, badParam("vmid", "VM "+wanted+" already exists")
		}

		return wanted, nil
	}

	vmid := 100
	for s.data.Guests[vmid] != nil {
		vmid++
	}

	return strconv.Itoa(vmid), nil
}

func (s *Server) nodeStatus(c call) (any, error) {
	node, err := s.onlineNode(c)
	if err != nil {
		return nil, err
	}

	usage := func(total, used int64) map[string]any {
		return map[string]any{"total": total, "used": used, "free": total - used, "avail": total - used}
	}

	return map[string]any{
		"cpu": node.CPUUsage, "loadavg": []string{"0.21", "0.16", "0.10"}, "uptime": 864000,
		"cpuinfo": map[string]any{"cores": node.CPUs / 2, "cpus": node.CPUs, "sockets": 1, "model": "AMD EPYC 7313P 16-Core Processor", "flags": cpuFlags},
		"memory":  usage(node.Memory, node.MemoryUsed), "swap": usage(8*bytesPerGB, bytesPerGB), "rootfs": usage(node.Disk, node.DiskUsed),
		"pveversion": "pve-manager/" + version + "/pvemock", "kversion": "Linux " + kernel, "current-kernel": map[string]any{"release": kernel},
	}, nil
}

func (s *Server) nodeNetwork(c call) (any, error) {
	node, err := s.onlineNode(c)
	if err != nil {
		return nil, err
	}

	index := slices.IndexFunc(s.data.Nodes, func(n Node) bool { return n.Name == node.Name })
	rows := []map[string]any{{"iface": "enp1s0", "type": "eth", "active": 1, "exists": 1, "method": "manual"}}

	filter := c.Form.Get("type")
	if filter != "" && filter != "eth" {
		rows = nil
	}

	for i, bridge := range node.Bridges {
		kind := cmp.Or(bridge.Type, "bridge")
		if filter != "" && filter != "any_bridge" && filter != kind {
			continue
		}

		row := map[string]any{"iface": bridge.Name, "type": kind, "active": 1, "autostart": 1, "method": "manual", "comments": bridge.Comment}
		if i == 0 {
			row["method"], row["bridge_ports"] = "static", "enp1s0"
			row["address"], row["cidr"], row["gateway"] = nodeIP(index), nodeIP(index)+"/24", "192.0.2.1"
		}

		rows = append(rows, row)
	}

	return rows, nil
}

func (s *Server) nodePCI(c call) (any, error) {
	if _, err := s.onlineNode(c); err != nil {
		return nil, err
	}

	return []map[string]any{{
		"id": "0000:03:00.0", "class": "0x020000", "vendor": "0x8086", "vendor_name": "Intel Corporation",
		"device": "0x1572", "device_name": "Ethernet Controller X710 for 10GbE SFP+", "iommugroup": 14,
	}}, nil
}

func (s *Server) storage(node, name string) *Storage {
	for i := range s.data.Storages {
		if s.data.Storages[i].Node == node && s.data.Storages[i].Name == name {
			return &s.data.Storages[i]
		}
	}

	return nil
}

func (s *Server) requestStorage(c call) (*Storage, error) {
	node, err := s.onlineNode(c)
	if err != nil {
		return nil, err
	}

	if storage := s.storage(node.Name, c.PathValue("storage")); storage != nil {
		return storage, nil
	}

	return nil, dief("storage '%s' does not exist", c.PathValue("storage"))
}

func (s *Server) storageStatus(c call) (any, error) {
	storage, err := s.requestStorage(c)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"type": storage.Type, "content": storage.Content, "active": 1, "enabled": 1, "shared": flag(storage.Shared),
		"total": storage.Total, "used": storage.Used, "avail": storage.Total - storage.Used,
	}, nil
}

func (s *Server) storageContent(c call) (any, error) {
	storage, err := s.requestStorage(c)
	if err != nil {
		return nil, err
	}

	rows := []map[string]any{}
	wanted := c.Form.Get("content")

	for content, files := range map[string]map[string]int64{contentISO: storage.ISOs, contentImport: storage.Images} {
		if wanted != "" && wanted != content {
			continue
		}

		for _, file := range slices.Sorted(maps.Keys(files)) {
			format := strings.TrimPrefix(path.Ext(file), ".")
			rows = append(rows, map[string]any{"volid": storage.Name + ":" + content + "/" + file, "content": content, "format": format, "size": files[file]})
		}
	}

	return rows, nil
}

// downloadURL adds a cloud image without fetching anything.
func (s *Server) downloadURL(c call) (any, error) {
	storage, err := s.requestStorage(c)
	if err != nil {
		return nil, err
	}

	content, file := c.Form.Get("content"), c.Form.Get("filename")

	switch {
	case content != contentImport:
		return nil, badParam("content", "pvemock only downloads cloud images")
	case !storage.holds(content):
		return nil, dief("storage '%s' is not configured for content-type '%s'", storage.Name, content)
	case !imageFile.MatchString(file):
		return nil, badParam("filename", "invalid filename or wrong extension")
	}

	failure := ""
	if _, exists := storage.Images[file]; exists {
		failure = "refusing to override existing file '" + file + "'"
	}

	return s.startTask(c, storage.Node, "download", 0, failure, func() { storage.Images[file] = 600 * bytesPerMB }, nil), nil
}

func (st *Storage) holds(content string) bool {
	return slices.Contains(strings.Split(st.Content, ","), content)
}
