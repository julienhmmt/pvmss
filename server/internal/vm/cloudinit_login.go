package vm

import (
	"errors"
	"fmt"
	"pvmss/server/internal/cluster"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// ErrInvalidCloudInit reports a cloud-init login the request may not set. Its
// text reaches the client, so it never repeats a submitted value.
var ErrInvalidCloudInit = errors.New("invalid cloud-init login")

// CloudInitRequest is the account to create in a clone on its first boot.
type CloudInitRequest struct {
	User     string   `json:"user,omitempty"`
	Password string   `json:"password,omitempty"`
	SSHKeys  []string `json:"sshKeys,omitempty"`
}

const (
	minCloudInitPassword = 8
	maxCloudInitPassword = 128
	maxCloudInitSSHKeys  = 10
	maxSSHKeyBytes       = 4096
)

var (
	cloudInitUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	// cloudInitPasswordRe allows printable ASCII only: the password is typed on
	// a console whose keyboard layout may lack anything else.
	cloudInitPasswordRe = regexp.MustCompile(`^[ -~]+$`)
	// sshCommentRe is what a key comment may contain. Proxmox writes the key
	// into YAML unquoted, where ": " or " #" would change its meaning.
	sshCommentRe = regexp.MustCompile(`^[A-Za-z0-9@._+-]+$`)
)

// reservedCloudInitUsers are root, and the words YAML reads as a boolean or
// null when Proxmox writes "user: <name>" unquoted.
var reservedCloudInitUsers = map[string]bool{
	"root": true, "y": true, "n": true, "yes": true, "no": true,
	"on": true, "off": true, "true": true, "false": true, "null": true,
}

var cloudInitSSHKeyTypes = map[string]bool{
	ssh.KeyAlgoED25519: true, ssh.KeyAlgoRSA: true,
	ssh.KeyAlgoECDSA256: true, ssh.KeyAlgoECDSA384: true, ssh.KeyAlgoECDSA521: true,
	ssh.KeyAlgoSKED25519: true, ssh.KeyAlgoSKECDSA256: true,
}

// SupportsCloudInitLogin reports whether a login can be set on a clone of
// tmpl. Windows is excluded: Proxmox stores its password unhashed. So
// is a template with its own user-data, which would ignore the login.
func SupportsCloudInitLogin(tmpl cluster.TemplateVM) bool {
	return tmpl.CloudInitCapable && !tmpl.CustomUserData && !strings.HasPrefix(tmpl.OSType, "w")
}

// resolveCloudInitLogin validates the requested login before a VMID is spent.
// It returns nil when the request sets none, so the clone keeps the
// template's account. When discovery is down the template's support is
// unknown: the clone goes ahead and a missing drive surfaces as a warning.
func resolveCloudInitLogin(req *CloudInitRequest, live cluster.TemplateVM) (*cluster.CloudInitLogin, error) {
	if req == nil || (req.User == "" && req.Password == "" && len(req.SSHKeys) == 0) {
		return nil, nil //nolint:nilnil // no login requested is a valid outcome
	}

	if templateLiveKnown(live) && !SupportsCloudInitLogin(live) {
		return nil, fmt.Errorf("%w: the template does not support it", ErrInvalidCloudInit)
	}

	return checkCloudInitLogin(*req, cluster.CloudInitConfig{})
}

// checkCloudInitLogin validates req against the VM's current login, which is
// zero for a new clone. The current user name is always allowed: the
// administrator may have chosen one that a user could not.
func checkCloudInitLogin(req CloudInitRequest, current cluster.CloudInitConfig) (*cluster.CloudInitLogin, error) {
	known := req.User != "" && req.User == current.User
	if !known && (!cloudInitUserRe.MatchString(req.User) || reservedCloudInitUsers[req.User]) {
		return nil, fmt.Errorf("%w: user name not allowed", ErrInvalidCloudInit)
	}

	if req.Password == "" && len(req.SSHKeys) == 0 && !current.PasswordSet {
		return nil, fmt.Errorf("%w: a password or an SSH key is required", ErrInvalidCloudInit)
	}

	if err := checkCloudInitPassword(req.Password); err != nil {
		return nil, err
	}

	keys, err := normalizeSSHKeys(req.SSHKeys)
	if err != nil {
		return nil, err
	}

	return &cluster.CloudInitLogin{User: req.User, Password: req.Password, SSHKeys: keys}, nil
}

// checkCloudInitPassword accepts an empty password: the login then relies on
// SSH keys.
func checkCloudInitPassword(password string) error {
	if password == "" {
		return nil
	}

	if len(password) < minCloudInitPassword || len(password) > maxCloudInitPassword || !cloudInitPasswordRe.MatchString(password) {
		return fmt.Errorf("%w: the password must be %d to %d unaccented characters", ErrInvalidCloudInit, minCloudInitPassword, maxCloudInitPassword)
	}

	return nil
}

func normalizeSSHKeys(raw []string) ([]string, error) {
	if len(raw) > maxCloudInitSSHKeys {
		return nil, fmt.Errorf("%w: at most %d SSH keys", ErrInvalidCloudInit, maxCloudInitSSHKeys)
	}

	keys := make([]string, 0, len(raw))

	for _, line := range raw {
		key, err := normalizeSSHKey(line)
		if err != nil {
			return nil, err
		}

		keys = append(keys, key)
	}

	return keys, nil
}

// normalizeSSHKey parses one public key line and rebuilds it from its parsed
// form. A comment that is not a plain word is dropped, never rejected.
func normalizeSSHKey(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxSSHKeyBytes || strings.ContainsAny(raw, "\r\n") {
		return "", fmt.Errorf("%w: SSH key too long or on several lines", ErrInvalidCloudInit)
	}

	key, comment, options, _, err := ssh.ParseAuthorizedKey([]byte(raw))
	if err != nil || len(options) > 0 || !cloudInitSSHKeyTypes[key.Type()] {
		return "", fmt.Errorf("%w: not a supported SSH public key", ErrInvalidCloudInit)
	}

	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if sshCommentRe.MatchString(comment) {
		line += " " + comment
	}

	return line, nil
}
