package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"pvmss/server/internal/logctx"
	"slices"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// proxmoxFormPassword is the PVE form field carrying a user password.
const proxmoxFormPassword = "password"

// Authenticate implements Client by exchanging username/password for a PVE
// ticket (proving the credentials are correct - ErrNotFound on a rejection,
// matching the fake's contract), then using that ticket, as that user, to
// determine admin status (Permissions.Modify at "/", granted by the
// PVMSS_Admin role per proxmox-permissions.md) and - for non-admins - the
// personal pool PVMSS provisioned for them (EnsurePoolUser's own
// "<pool>@pve" convention, mirrored here in reverse).
func (p Proxmox) Authenticate(ctx context.Context, username, password string) (Identity, error) {
	return p.authenticate(ctx, username, password, "")
}

// VerifyTOTP submits the original signed ticket to the issuing cluster.
func (p Proxmox) VerifyTOTP(ctx context.Context, challenge *TOTPChallengeError, code string) (Identity, error) {
	if challenge.ticket == "" || challenge.issuer != p.httpClient || challenge.base != p.rest().base {
		return Identity{}, ErrUnsupportedTFA
	}

	return p.authenticate(ctx, challenge.Username, tfaResponse(code), challenge.ticket)
}

func (p Proxmox) authenticate(ctx context.Context, username, password, challenge string) (Identity, error) {
	issuer := p.httpClient
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, username, password, challenge)
	if pending, ok := errors.AsType[*TOTPChallengeError](err); ok {
		pending.issuer = issuer
		pending.base = rest.base

		return Identity{}, pending
	}

	if err != nil {
		return Identity{}, err
	}

	userRest := rest.withTicket(ticket, csrf)

	isAdmin, err := proxmoxHasPermission(ctx, userRest, "/", "Permissions.Modify")
	if err != nil {
		return Identity{}, err
	}

	var pool string

	if !isAdmin {
		pool, err = proxmoxOwnedPool(ctx, rest, username)
		if err != nil {
			return Identity{}, err
		}
	}

	return Identity{Username: username, Pool: pool, IsAdmin: isAdmin}, nil
}

// proxmoxTicketAuth exchanges credentials for a PVE ticket + CSRF prevention
// token via POST /access/ticket. Deliberately does not reuse
// proxmoxRESTClient.do: this call must not carry any prior authentication
// (it IS the credential check), and a rejected login is a 401 that must map
// to ErrNotFound (wrong credentials), not the generic wrapped-error path.
func proxmoxTicketAuth(ctx context.Context, rest proxmoxRESTClient, username, password, challenge string) (ticket, csrf string, err error) {
	form := url.Values{"username": {username}, proxmoxFormPassword: {password}, "new-format": {"1"}}

	if challenge != "" {
		form.Set("tfa-challenge", challenge)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rest.base+"/access/ticket", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", fmt.Errorf("build ticket request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// Same span shape as proxmoxRESTClient.attempt, so a slow login (Proxmox
	// delays rejected credentials) shows up in traces. No username or body.
	_, span := otel.Tracer(tracerName).Start(ctx, "POST /access/ticket",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("cluster", rest.cluster), attribute.String("http.request.method", http.MethodPost),
			attribute.String("url.template", "/access/ticket")))
	defer span.End()

	resp, err := rest.http.Do(req)
	if err != nil {
		span.SetStatus(codes.Error, "unreachable")

		return "", "", fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))

	if resp.StatusCode == http.StatusUnauthorized {
		return "", "", ErrNotFound
	}

	if resp.StatusCode >= http.StatusBadRequest {
		return "", "", fmt.Errorf("proxmox ticket auth: HTTP %d", resp.StatusCode)
	}

	var envelope struct {
		Data ticketResponse `json:"data"`
	}
	if err := decodeJSONBody(resp, &envelope); err != nil {
		return "", "", err
	}

	return envelope.Data.validate(username, challenge)
}

type ticketResponse struct {
	NeedTFA             json.RawMessage `json:"NeedTFA"`
	Ticket              string          `json:"ticket"`
	CSRFPreventionToken string          `json:"CSRFPreventionToken"`
}

func (data ticketResponse) validate(username, challenge string) (string, string, error) {
	if data.NeedTFA != nil || strings.HasPrefix(data.Ticket, "PVE:!tfa!") {
		if challenge != "" || (string(data.NeedTFA) != "1" && string(data.NeedTFA) != "true") || !offersCode(data.Ticket) {
			return "", "", ErrUnsupportedTFA
		}

		return "", "", &TOTPChallengeError{Username: username, ticket: data.Ticket}
	}

	if data.Ticket == "" || data.CSRFPreventionToken == "" || (challenge != "" && !strings.HasPrefix(data.Ticket, "PVE:"+username+":")) {
		return "", "", ErrUnsupportedTFA
	}

	return data.Ticket, data.CSRFPreventionToken, nil
}

// proxmoxHasPermission checks one privilege at one path for the ticket's own
// user via GET /access/permissions?path=... - any authenticated user may
// query their own effective permissions, no elevated privilege required.
// PVE always nests the response as path -> {privilege: propagate-bool}, even
// for a single requested path (pve-access-control's AccessControl.pm
//
//	`permissions` method: `$res = {$path => $perms}`) - never a flat
//
// privilege map.
func proxmoxHasPermission(ctx context.Context, rest proxmoxRESTClient, path, privilege string) (bool, error) {
	raw, err := rest.do(ctx, http.MethodGet, "/access/permissions", url.Values{"path": {path}})
	if err != nil {
		return false, err
	}

	var perms map[string]map[string]int
	if err := decodeData(raw, &perms); err != nil {
		return false, fmt.Errorf("decode permissions: %w", err)
	}

	return perms[path][privilege] == 1, nil
}

// proxmoxOwnedPool derives the caller's personal pool from their direct ACL,
// read with the service account: a PVMSS pool name alone proves no ownership. A
// generated "<pool>@pve" user prefers its namesake among its grants.
func proxmoxOwnedPool(ctx context.Context, rest proxmoxRESTClient, username string) (string, error) {
	candidate, isPVE := strings.CutSuffix(username, "@pve")

	matches, err := proxmoxACLPools(ctx, rest, username)
	if err != nil {
		if isPVE {
			return "", err
		}

		// Realm sign-in keeps working without a pool when the lookup fails.
		logctx.From(ctx).WarnContext(ctx, "pool acl lookup failed", "error", err)

		return "", nil
	}

	if slices.Contains(matches, candidate) {
		return candidate, nil
	}

	if len(matches) == 0 {
		// A hand-made "<pool>@pve" pair keeps its name match; PVMSS pools need the grant.
		if !isPVE || strings.HasPrefix(candidate, managedPoolPrefix) {
			return "", nil
		}

		return proxmoxNamedPool(ctx, rest, candidate)
	}

	if len(matches) > 1 {
		logctx.From(ctx).WarnContext(ctx, "pool multiple matches", "pools", matches)
	}

	return matches[0], nil
}

// managedPoolPrefix mirrors pools.PoolPrefix (importing pools here would cycle).
const managedPoolPrefix = "pvmss-"

// proxmoxACLPools lists, sorted, the PVMSS pools the user's own ACL grants, in
// the exact shape SetPoolACL writes: type user, poolRoleName, path
// /pool/pvmss-*. Inherited and group grants are ignored on purpose, so a broad
// role never anchors a user to someone else's pool.
func proxmoxACLPools(ctx context.Context, rest proxmoxRESTClient, username string) ([]string, error) {
	raw, err := rest.do(ctx, http.MethodGet, "/access/acl", nil)
	if err != nil {
		return nil, fmt.Errorf("pool acl lookup: %w", err)
	}

	var rows []struct {
		Path   string `json:"path"`
		UGID   string `json:"ugid"`
		Type   string `json:"type"`
		RoleID string `json:"roleid"`
	}
	if err := decodeData(raw, &rows); err != nil {
		return nil, fmt.Errorf("pool acl decode: %w", err)
	}

	var matches []string

	for _, row := range rows {
		pool, ok := strings.CutPrefix(row.Path, "/pool/")
		if ok && row.Type == "user" && row.UGID == username && row.RoleID == poolRoleName && strings.HasPrefix(pool, managedPoolPrefix) {
			matches = append(matches, pool)
		}
	}

	slices.Sort(matches)

	return matches, nil
}

// proxmoxNamedPool returns name when a pool of that name exists, else "".
func proxmoxNamedPool(ctx context.Context, rest proxmoxRESTClient, name string) (string, error) {
	pools, err := proxmoxListPools(ctx, rest)
	if err != nil {
		return "", err
	}

	for _, pool := range pools {
		if pool.Name == name {
			return name, nil
		}
	}

	return "", nil
}

// proxmoxACLPool is the first pool of proxmoxACLPools, "" when there is none.
func proxmoxACLPool(ctx context.Context, rest proxmoxRESTClient, username string) (string, error) {
	matches, err := proxmoxACLPools(ctx, rest, username)
	if err != nil || len(matches) == 0 {
		return "", err
	}

	if len(matches) > 1 {
		logctx.From(ctx).WarnContext(ctx, "pool multiple matches", "pools", matches)
	}

	return matches[0], nil
}

// ChangePassword implements Client by re-authenticating as username with
// oldPassword (ErrNotFound if that fails, matching Authenticate's contract)
// and then setting the new password with that same ticket - a genuine
// self-service change, requiring no elevated privilege.
func (p Proxmox) ChangePassword(ctx context.Context, username, oldPassword, newPassword string) error {
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, username, oldPassword, "")
	if err != nil {
		return err
	}

	userRest := rest.withTicket(ticket, csrf)

	_, err = userRest.do(ctx, http.MethodPut, "/access/password", url.Values{
		"userid":            {username},
		proxmoxFormPassword: {newPassword},
	})

	return err
}

// isNodeUnavailable reports whether err is Proxmox's inter-node connection
// failure (HTTP 595): the API node could not reach the target node's pveproxy,
// in practice because the node is offline. Per-node enumerations skip such
// nodes instead of failing the whole listing.
func isNodeUnavailable(err error) bool {
	var rejection *RejectionError

	return errors.As(err, &rejection) && rejection.Status == 595
}

// TOTPChallengeError carries a pending login. Its error text must never include the ticket.
type TOTPChallengeError struct {
	issuer   *http.Client
	base     string
	Username string
	ticket   string
}

func (*TOTPChallengeError) Error() string { return "totp challenge pending" }

// ErrUnsupportedTFA rejects incomplete or unsupported authentication responses.
var ErrUnsupportedTFA = errors.New("unsupported proxmox authentication response")

// offersCode reports whether the challenge can be answered by typing: a TOTP
// code, or a recovery key while unused ones are left.
func offersCode(ticket string) bool {
	payload, ok := strings.CutPrefix(ticket, "PVE:!tfa!")
	if !ok {
		return false
	}

	encoded, signature, ok := strings.Cut(payload, ":")
	if !ok || signature == "" {
		return false
	}

	raw, err := url.PathUnescape(encoded)

	var factors struct {
		TOTP     bool  `json:"totp"`
		Recovery []int `json:"recovery"`
	}

	return err == nil && json.Unmarshal([]byte(raw), &factors) == nil && (factors.TOTP || len(factors.Recovery) > 0)
}

// tfaResponse prefixes what the person typed: recovery keys contain dashes,
// TOTP codes are digits only.
func tfaResponse(code string) string {
	if strings.Contains(code, "-") {
		return "recovery:" + code
	}

	return "totp:" + code
}
