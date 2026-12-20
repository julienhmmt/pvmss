package cluster

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const (
	permissionPath = "path"
	permissionUser = "userid"
)

var errIncompletePrivileges = errors.New("incomplete Proxmox privilege data")

// SelfServiceBlocked is independent of portal administration. PVEAdmin
// excludes a user from self-service without granting portal privileges.
func (p Proxmox) SelfServiceBlocked(ctx context.Context, username string) (bool, error) {
	if username == "" || strings.ContainsAny(username, "/!") {
		return false, errIncompletePrivileges
	}

	rest := p.rest()

	raw, err := rest.do(ctx, http.MethodGet, "/access/permissions", url.Values{permissionPath: {"/"}, permissionUser: {username}})
	if err != nil {
		return false, err
	}

	var perms map[string]map[string]*int
	if err := decodeData(raw, &perms); err != nil {
		return false, err
	}

	root := perms["/"]
	if root == nil {
		return false, errIncompletePrivileges
	}
	// A zero propagation flag still grants the privilege at the root.
	if value, ok := root["Permissions.Modify"]; ok {
		if value == nil {
			return false, errIncompletePrivileges
		}

		return true, nil
	}

	return rootAdminRole(ctx, rest, username)
}

type rootACL struct{ Path, Type, UGID, RoleID string }

func (r rootACL) complete() bool {
	return r.Path != "" && r.Type != "" && r.UGID != "" && r.RoleID != ""
}

func (r rootACL) admin() bool {
	return r.Path == "/" && (r.RoleID == "Administrator" || r.RoleID == "PVEAdmin")
}

func rootAdminRole(ctx context.Context, rest proxmoxRESTClient, username string) (bool, error) {
	raw, err := rest.do(ctx, http.MethodGet, "/access/acl", nil)
	if err != nil {
		return false, err
	}

	var rows []rootACL
	if err := decodeData(raw, &rows); err != nil {
		return false, err
	}

	if rows == nil {
		return false, errIncompletePrivileges
	}

	var groups []string

	for _, row := range rows {
		if !row.complete() {
			return false, errIncompletePrivileges
		}

		if !row.admin() {
			continue
		}

		switch row.Type {
		case "user":
			if row.UGID == username {
				return true, nil
			}
		case "group":
			groups = append(groups, row.UGID)
		case "token":
			continue
		default:
			return false, errIncompletePrivileges
		}
	}

	if len(groups) == 0 {
		return false, nil
	}

	return inAdminGroup(ctx, rest, username, groups)
}

func inAdminGroup(ctx context.Context, rest proxmoxRESTClient, username string, groups []string) (bool, error) {
	raw, err := rest.do(ctx, http.MethodGet, "/access/users/"+url.PathEscape(username), nil)
	if err != nil {
		return false, err
	}

	var user struct{ Groups []string }
	if err := decodeData(raw, &user); err != nil {
		return false, err
	}

	if user.Groups == nil {
		return false, errIncompletePrivileges
	}

	return slices.ContainsFunc(user.Groups, func(group string) bool { return slices.Contains(groups, group) }), nil
}

// SelfServiceChecker checks current privileges independently of a session.
type SelfServiceChecker interface {
	SelfServiceBlocked(ctx context.Context, username string) (bool, error)
}
