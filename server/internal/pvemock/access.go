package pvemock

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 default algorithm
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	adminRole   = "Administrator"
	recoveryID  = "recovery"
	paramUserID = "userid"
	paramPasswd = "password"
	paramPath   = "path"

	minPasswordLength = 8
)

func (s *Server) accessRoutes() {
	s.public("POST /access/ticket", s.login, "username", paramPasswd, "new-format", "tfa-challenge", "realm")
	s.public("GET /access/domains", s.listRealms)
	s.public("POST /access/openid/auth-url", s.openIDAuthURL, "realm", "redirect-url")
	s.public("POST /access/openid/login", s.openIDLogin, "code", "state", "redirect-url")
	s.handle("GET /access/permissions", s.permissions, paramPath, paramUserID)
	s.handle("PUT /access/password", s.changePassword, paramUserID, paramPasswd, "confirmation-password")
	s.handle("GET /access/acl", s.listACL)
	s.handle("PUT /access/acl", s.updateACL, paramPath, "users", "groups", "roles", "propagate", "delete")
	s.handle("GET /access/roles", s.listRoles)
	s.handle("POST /access/roles", s.createRole, "roleid", "privs")
	s.handle("GET /access/users", s.listUsers)
	s.handle("POST /access/users", s.createUser, paramUserID, paramPasswd, "comment", "enable", "groups", "email")
	s.handle("GET /access/users/{user}", s.getUser)
	s.handle("DELETE /access/users/{user}", s.deleteUser)
	s.handle("PUT /access/users/{user}/unlock-tfa", s.unlockTFA)
	s.handle("GET /access/tfa/{user}", s.listTFA)
	s.handle("POST /access/tfa/{user}", s.addTFA, "type", "totp", "value", "description", paramPasswd)
	s.handle("DELETE /access/tfa/{user}/{id}", s.deleteTFA, paramPasswd)
	s.handle("GET /pools", s.listPools, "poolid")
	s.handle("POST /pools", s.createPool, "poolid", "comment")
	s.handle("PUT /pools", s.updatePool, "poolid", "comment")
	s.handle("DELETE /pools/{pool}", s.deletePool)
}

func randomHex(size int) string {
	raw := make([]byte, size)
	_, _ = rand.Read(raw)

	return hex.EncodeToString(raw)
}

var errAuth = &apiError{status: http.StatusUnauthorized, message: "authentication failure"}

// authenticate checks the API token, or the ticket cookie and its CSRF token.
func (s *Server) authenticate(r *http.Request) (user string, ticket bool, err error) {
	if r.Header.Get("Authorization") == "PVEAPIToken="+TokenID+"="+TokenSecret {
		return TokenID, false, nil
	}

	cookie, err := r.Cookie("PVEAuthCookie")
	if err != nil {
		return "", false, failf(http.StatusUnauthorized, "No ticket")
	}

	user, ok := s.sessions[cookie.Value]
	if !ok {
		return "", false, failf(http.StatusUnauthorized, "permission denied - invalid PVE ticket")
	}

	if r.Method != http.MethodGet && r.Header.Get("CSRFPreventionToken") != csrfToken(cookie.Value) {
		return "", false, failf(http.StatusUnauthorized, "Permission denied - invalid csrf token")
	}

	return user, true, nil
}

func csrfToken(ticket string) string { return "csrf:" + ticket[strings.LastIndexByte(ticket, ':')+1:] }

func (s *Server) openSession(name string) map[string]any {
	ticket := "PVE:" + name + ":" + strings.ToUpper(randomHex(4)) + "::" + randomHex(32)
	s.sessions[ticket] = name

	return map[string]any{"username": name, "ticket": ticket, "CSRFPreventionToken": csrfToken(ticket)}
}

func (s *Server) login(c call) (any, error) {
	name, password := c.Form.Get("username"), c.Form.Get(paramPasswd)

	user := s.data.Users[name]
	if user == nil || user.Disabled {
		return nil, errAuth
	}

	if challenge := c.Form.Get("tfa-challenge"); challenge != "" {
		if s.challenges[challenge] != name || !user.acceptsCode(password) {
			return nil, errAuth
		}

		delete(s.challenges, challenge)

		return s.openSession(name), nil
	}

	if user.Password == "" || password != user.Password {
		return nil, errAuth
	}

	if user.totpSecret == "" {
		return s.openSession(name), nil
	}

	factors, err := json.Marshal(map[string]any{"totp": true, recoveryID: recoveryIndexes(user.recovery)})
	if err != nil {
		return nil, err
	}

	ticket := "PVE:!tfa!" + url.QueryEscape(string(factors)) + ":" + strings.ToUpper(randomHex(4)) + "::" + randomHex(32)
	s.challenges[ticket] = name

	return map[string]any{"username": name, "ticket": ticket, "NeedTFA": 1}, nil
}

func recoveryIndexes(keys []string) []int {
	indexes := make([]int, len(keys))
	for i := range indexes {
		indexes[i] = i
	}

	return indexes
}

// acceptsCode checks a "totp:123456" or "recovery:<key>" answer. A recovery key works once.
func (u *User) acceptsCode(answer string) bool {
	kind, code, _ := strings.Cut(answer, ":")

	switch kind {
	case "totp":
		return validTOTP(u.totpSecret, code, time.Now())
	case recoveryID:
		index := slices.Index(u.recovery, code)
		if index < 0 {
			return false
		}

		u.recovery = slices.Delete(u.recovery, index, index+1)

		return true
	default:
		return false
	}
}

// TOTPCode returns the six-digit RFC 6238 code of secret at the given time.
func TOTPCode(secret string, at time.Time) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(strings.ToUpper(secret), "="))
	if err != nil {
		return "", fmt.Errorf("decode totp secret: %w", err)
	}

	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f

	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:offset+4])&0x7fffffff)%1_000_000), nil
}

func validTOTP(secret, code string, now time.Time) bool {
	for _, skew := range []time.Duration{0, -30 * time.Second, 30 * time.Second} {
		if want, err := TOTPCode(secret, now.Add(skew)); err == nil && want == code {
			return true
		}
	}

	return false
}

func (s *Server) listRealms(call) (any, error) {
	rows := []map[string]any{}
	for _, realm := range slices.Sorted(maps.Keys(s.data.Realms)) {
		rows = append(rows, map[string]any{"realm": realm, "type": s.data.Realms[realm]})
	}

	return rows, nil
}

// openIDAuthURL points straight back at the callback, so no identity provider is needed.
func (s *Server) openIDAuthURL(c call) (any, error) {
	if s.data.Realms[c.Form.Get("realm")] != "openid" {
		return nil, dief("authentication domain '%s' does not exist", c.Form.Get("realm"))
	}

	target, err := url.Parse(c.Form.Get("redirect-url"))
	if err != nil {
		return nil, badParam("redirect-url", "invalid URL")
	}

	state := randomHex(16)
	s.oidcStates[state] = true
	target.RawQuery = url.Values{"code": {OpenIDCode}, "state": {state}}.Encode()

	return target.String(), nil
}

func (s *Server) openIDLogin(c call) (any, error) {
	state := c.Form.Get("state")
	if c.Form.Get("code") != OpenIDCode || !s.oidcStates[state] {
		return nil, errAuth
	}

	delete(s.oidcStates, state)

	return s.openSession(s.data.OpenIDUser), nil
}

// permissions reports what PVMSS reads: whether the user administers the cluster.
func (s *Server) permissions(c call) (any, error) {
	user, path := c.Form.Get(paramUserID), c.Form.Get(paramPath)
	if user == "" {
		user = c.user
	}

	if path == "" {
		path = "/"
	}

	privileges := map[string]int{}
	if s.isAdmin(user) {
		privileges["Permissions.Modify"], privileges["Sys.Audit"], privileges["VM.Allocate"] = 1, 1, 1
	}

	return map[string]any{path: privileges}, nil
}

func (s *Server) isAdmin(user string) bool {
	return slices.ContainsFunc(s.data.ACL, func(acl ACL) bool {
		return acl.Path == "/" && acl.User == user && acl.Role == adminRole
	})
}

func checkPassword(password string) error {
	if len(password) < minPasswordLength {
		return badParam(paramPasswd, fmt.Sprintf("value must be at least %d characters long", minPasswordLength))
	}

	return nil
}

func (s *Server) changePassword(c call) (any, error) {
	name := c.Form.Get(paramUserID)
	if !c.ticket || (name != c.user && !s.isAdmin(c.user)) {
		return nil, failf(http.StatusForbidden, "Permission check failed")
	}

	user, err := s.user(name)
	if err != nil {
		return nil, err
	}

	if err := checkPassword(c.Form.Get(paramPasswd)); err != nil {
		return nil, err
	}

	user.Password = c.Form.Get(paramPasswd)

	return nil, nil
}

func (s *Server) listACL(call) (any, error) {
	rows := make([]map[string]any, 0, len(s.data.ACL))
	for _, acl := range s.data.ACL {
		rows = append(rows, map[string]any{paramPath: acl.Path, "ugid": acl.User, "type": "user", "roleid": acl.Role, "propagate": 1})
	}

	return rows, nil
}

func (s *Server) updateACL(c call) (any, error) {
	path, roles := c.Form.Get(paramPath), c.Form.Get("roles")
	if roles == "" {
		return nil, badParam("roles", "property is missing and it is not optional")
	}

	for role := range strings.SplitSeq(roles, ",") {
		if _, ok := s.data.Roles[role]; !ok {
			return nil, dief("role '%s' does not exist", role)
		}

		for name := range strings.SplitSeq(c.Form.Get("users"), ",") {
			if _, err := s.user(name); err != nil {
				return nil, err
			}

			acl := ACL{Path: path, User: name, Role: role}
			s.data.ACL = slices.DeleteFunc(s.data.ACL, func(old ACL) bool { return old == acl })

			if c.Form.Get("delete") != "1" {
				s.data.ACL = append(s.data.ACL, acl)
			}
		}
	}

	return nil, nil
}

func (s *Server) listRoles(call) (any, error) {
	rows := []map[string]any{}
	for _, role := range slices.Sorted(maps.Keys(s.data.Roles)) {
		rows = append(rows, map[string]any{"roleid": role, "privs": s.data.Roles[role]})
	}

	return rows, nil
}

func (s *Server) createRole(c call) (any, error) {
	role := c.Form.Get("roleid")
	if _, ok := s.data.Roles[role]; ok {
		return nil, dief("create role failed: role '%s' already exists", role)
	}

	s.data.Roles[role] = c.Form.Get("privs")

	return nil, nil
}

func (s *Server) user(name string) (*User, error) {
	if user := s.data.Users[name]; user != nil {
		return user, nil
	}

	return nil, dief("no such user ('%s')", name)
}

func (s *Server) listUsers(call) (any, error) {
	rows := []map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(s.data.Users)) {
		rows = append(rows, map[string]any{paramUserID: name, "enable": flag(!s.data.Users[name].Disabled), "expire": 0})
	}

	return rows, nil
}

func (s *Server) createUser(c call) (any, error) {
	name := c.Form.Get(paramUserID)

	_, realm, ok := strings.Cut(name, "@")
	if !ok || s.data.Realms[realm] == "" {
		return nil, badParam(paramUserID, "value '"+name+"' does not look like a valid user name")
	}

	if s.data.Users[name] != nil {
		return nil, dief("create user failed: user '%s' already exists", name)
	}

	if c.Form.Has(paramPasswd) {
		if err := checkPassword(c.Form.Get(paramPasswd)); err != nil {
			return nil, err
		}
	}

	s.data.Users[name] = &User{Password: c.Form.Get(paramPasswd), Disabled: c.Form.Get("enable") == "0"}

	return nil, nil
}

func (s *Server) getUser(c call) (any, error) {
	user, err := s.user(c.PathValue("user"))
	if err != nil {
		return nil, err
	}

	return map[string]any{"enable": flag(!user.Disabled), "expire": 0, "groups": []string{}, "tokens": map[string]any{}}, nil
}

func (s *Server) deleteUser(c call) (any, error) {
	name := c.PathValue("user")
	if _, err := s.user(name); err != nil {
		return nil, err
	}

	delete(s.data.Users, name)
	s.data.ACL = slices.DeleteFunc(s.data.ACL, func(acl ACL) bool { return acl.User == name })
	maps.DeleteFunc(s.sessions, func(_, user string) bool { return user == name })

	return nil, nil
}

func (s *Server) unlockTFA(c call) (any, error) {
	_, err := s.user(c.PathValue("user"))

	return false, err
}

func (s *Server) listTFA(c call) (any, error) {
	rows := []map[string]any{}

	user := s.data.Users[c.PathValue("user")]
	if user == nil {
		return rows, nil
	}

	if user.totpSecret != "" {
		rows = append(rows, map[string]any{"id": "totp-1", "type": "totp", "description": "PVMSS", "created": time.Now().Unix()})
	}

	if user.recovery != nil {
		rows = append(rows, map[string]any{"id": recoveryID, "type": recoveryID, "description": "", "created": time.Now().Unix()})
	}

	return rows, nil
}

// tfaTarget returns the account whose factors change, after checking the caller's password.
func (s *Server) tfaTarget(c call) (*User, error) {
	name := c.PathValue("user")
	if !c.ticket || (name != c.user && !s.isAdmin(c.user)) {
		return nil, failf(http.StatusForbidden, "Permission check failed")
	}

	if caller := s.data.Users[c.user]; caller == nil || c.Form.Get(paramPasswd) != caller.Password {
		return nil, errAuth
	}

	return s.user(name)
}

func (s *Server) addTFA(c call) (any, error) {
	user, err := s.tfaTarget(c)
	if err != nil {
		return nil, err
	}

	switch c.Form.Get("type") {
	case "totp":
		uri, err := url.Parse(c.Form.Get("totp"))
		if err != nil || !validTOTP(uri.Query().Get("secret"), c.Form.Get("value"), time.Now()) {
			return nil, failf(http.StatusBadRequest, "failed to verify TOTP challenge")
		}

		user.totpSecret = uri.Query().Get("secret")

		return map[string]any{"id": "totp-1"}, nil
	case recoveryID:
		if user.recovery != nil {
			return nil, failf(http.StatusBadRequest, "user already has recovery keys")
		}

		user.recovery = make([]string, 10)
		for i := range user.recovery {
			h := randomHex(8)
			user.recovery[i] = h[:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:]
		}

		return map[string]any{"id": recoveryID, recoveryID: slices.Clone(user.recovery)}, nil
	default:
		return nil, badParam("type", "value '"+c.Form.Get("type")+"' does not have a value in the enumeration")
	}
}

func (s *Server) deleteTFA(c call) (any, error) {
	user, err := s.tfaTarget(c)
	if err != nil {
		return nil, err
	}

	if c.PathValue("id") == recoveryID {
		user.recovery = nil
	} else {
		user.totpSecret = ""
	}

	return nil, nil
}

func (s *Server) listPools(call) (any, error) {
	rows := []map[string]any{}
	for _, pool := range slices.Sorted(maps.Keys(s.data.Pools)) {
		rows = append(rows, map[string]any{"poolid": pool, "comment": s.data.Pools[pool]})
	}

	return rows, nil
}

func (s *Server) createPool(c call) (any, error) {
	pool := c.Form.Get("poolid")
	if pool == "" {
		return nil, badParam("poolid", "property is missing and it is not optional")
	}

	if _, ok := s.data.Pools[pool]; ok {
		return nil, dief("create pool failed: pool '%s' already exists", pool)
	}

	s.data.Pools[pool] = c.Form.Get("comment")

	return nil, nil
}

func (s *Server) updatePool(c call) (any, error) {
	pool := c.Form.Get("poolid")
	if _, ok := s.data.Pools[pool]; !ok {
		return nil, dief("update pools failed: pool '%s' does not exist", pool)
	}

	if c.Form.Has("comment") {
		s.data.Pools[pool] = c.Form.Get("comment")
	}

	return nil, nil
}

func (s *Server) deletePool(c call) (any, error) {
	pool := c.PathValue("pool")
	if _, ok := s.data.Pools[pool]; !ok {
		return nil, dief("delete pool failed: pool '%s' does not exist", pool)
	}

	for _, vmid := range slices.Sorted(maps.Keys(s.data.Guests)) {
		if s.data.Guests[vmid].Pool == pool {
			return nil, dief("delete pool failed: pool '%s' is not empty (contains VM %s)", pool, strconv.Itoa(vmid))
		}
	}

	delete(s.data.Pools, pool)
	s.data.ACL = slices.DeleteFunc(s.data.ACL, func(acl ACL) bool { return acl.Path == "/pool/"+pool })

	return nil, nil
}
