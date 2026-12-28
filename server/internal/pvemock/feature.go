package pvemock

import (
	"regexp"
	"strings"
)

// diskSlot matches the config keys that hold a volume.
var diskSlot = regexp.MustCompile(`^(?:(?:virtio|scsi|sata|ide)\d+|efidisk0|tpmstate0)$`)

func (s *Server) guestFeature(c call, g *Guest) (any, error) {
	if feature := c.Form.Get("feature"); feature != "snapshot" {
		return nil, badParam("feature", "the mock only answers for 'snapshot'")
	}

	return map[string]any{"hasFeature": flag(s.canSnapshot(g)), "nodes": []string{g.Node}}, nil
}

// canSnapshot is has_feature('snapshot'): every volume must support it, EFI and TPM included.
func (s *Server) canSnapshot(g *Guest) bool {
	for key, value := range g.Config {
		if !diskSlot.MatchString(key) || strings.Contains(value, "media=cdrom") {
			continue
		}

		volume, _, _ := strings.Cut(value, ",")
		name, _, _ := strings.Cut(volume, ":")

		storage := s.storage(g.Node, name)
		if storage == nil {
			return false
		}

		switch storage.Type {
		case "zfspool", "zfs", "lvmthin", "rbd", "btrfs":
		case "dir", "nfs", "cifs", "cephfs", "lvm":
			if !strings.HasSuffix(volume, ".qcow2") {
				return false
			}
		default:
			return false
		}
	}

	return true
}
