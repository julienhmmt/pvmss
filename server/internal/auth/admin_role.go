package auth

// AdminRole scopes local administrators independently of Proxmox ACLs.
type AdminRole string

// Valid reports whether the owner can assign this role to a local account.
func (r AdminRole) Valid() bool {
	return r == RoleAdmin || r == RoleOperator || r == RoleAuditor
}

// Local administrator roles. Owner privileges are resolved separately.
const (
	// RoleAdmin preserves full access subject to owner-only checks.
	RoleAdmin    AdminRole = "admin"
	RoleAuditor  AdminRole = "auditor"
	RoleOperator AdminRole = "operator"
)
