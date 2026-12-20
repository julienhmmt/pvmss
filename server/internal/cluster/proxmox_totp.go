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
)

// TOTPManager enrolls and removes second factors. Proxmox refuses API tokens
// for both, so each call signs in with the person's own password.
type TOTPManager interface {
	// HasTOTP reports whether the account already has a second factor.
	HasTOTP(ctx context.Context, username string) (bool, error)
	// EnrollTOTP returns the account's first recovery keys, shown once. They are
	// nil when Proxmox added the factor but refused to generate them.
	EnrollTOTP(ctx context.Context, username, password, secret, code string) ([]string, error)
	// GenerateRecoveryKeys replaces the account's recovery keys. code answers
	// the second factor: a TOTP code or one of the old keys.
	GenerateRecoveryKeys(ctx context.Context, username, password, code string) ([]string, error)
	ResetTOTP(ctx context.Context, admin, adminPassword, adminCode, target string) error
}

// Errors of the enrollment and reset flows.
var (
	ErrTOTPAlreadyEnabled = errors.New("account already has a second factor")
	ErrInvalidTOTPCode    = errors.New("proxmox rejected the totp code")
	ErrAdminTOTPRequired  = errors.New("the proxmox administrator needs a totp code")
	ErrTOTPCodeRequired   = errors.New("the account needs a second factor code")
	ErrNoTOTP             = errors.New("account has no second factor")
)

const (
	proxmoxTFAPath    = "/access/tfa/"
	proxmoxRecoveryID = "recovery"
)

// TOTPURI builds the otpauth URI the Proxmox GUI would build for this secret.
func TOTPURI(username, secret string) string {
	return "otpauth://totp/PVMSS:" + url.PathEscape(username) + "?secret=" + url.QueryEscape(secret) +
		"&period=30&digits=6&algorithm=SHA1&issuer=PVMSS"
}

// HasTOTP reads the factor list with the service token, which Proxmox allows.
func (p Proxmox) HasTOTP(ctx context.Context, username string) (bool, error) {
	ids, err := listFactors(ctx, p.rest(), proxmoxTFAPath+url.PathEscape(username))

	return len(ids) > 0, err
}

// EnrollTOTP adds a TOTP factor to the caller's own account.
func (p Proxmox) EnrollTOTP(ctx context.Context, username, password, secret, code string) ([]string, error) {
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, username, password, "")
	if _, pending := errors.AsType[*TOTPChallengeError](err); pending || errors.Is(err, ErrUnsupportedTFA) {
		return nil, ErrTOTPAlreadyEnabled
	}

	if err != nil {
		return nil, err
	}

	userRest := rest.withTicket(ticket, csrf)
	_, err = userRest.do(ctx, http.MethodPost, proxmoxTFAPath+url.PathEscape(username), url.Values{
		"type":              {"totp"},
		"totp":              {TOTPURI(username, secret)},
		"value":             {code},
		"description":       {"PVMSS"},
		proxmoxFormPassword: {password},
	})

	if rejection, ok := errors.AsType[*RejectionError](err); ok && rejection.Status == http.StatusBadRequest {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTOTPCode, err)
	}

	if err != nil {
		return nil, err
	}

	// The factor is in place: failing now would only hide that from the user,
	// who can generate keys later from the profile.
	keys, err := addRecoveryKeys(ctx, userRest, username, password)
	if err != nil {
		logctx.From(ctx).WarnContext(ctx, "recovery keys not generated", "error", err)
	}

	return keys, nil
}

// GenerateRecoveryKeys signs in as the account and replaces its recovery keys.
func (p Proxmox) GenerateRecoveryKeys(ctx context.Context, username, password, code string) ([]string, error) {
	userRest, err := p.userSession(ctx, username, password, code)
	if err != nil {
		return nil, err
	}

	userPath := proxmoxTFAPath + url.PathEscape(username)

	ids, err := listFactors(ctx, userRest, userPath)
	if err != nil {
		return nil, err
	}

	// Keys without TOTP would lock the account out of PVMSS enrollment.
	if len(ids) == 0 {
		return nil, ErrNoTOTP
	}

	// Proxmox keeps one recovery set and refuses to add a second one.
	if slices.Contains(ids, proxmoxRecoveryID) {
		if err := deleteFactor(ctx, userRest, userPath, proxmoxRecoveryID, username, password); err != nil {
			return nil, err
		}
	}

	return addRecoveryKeys(ctx, userRest, username, password)
}

func addRecoveryKeys(ctx context.Context, userRest proxmoxRESTClient, username, password string) ([]string, error) {
	data, err := userRest.do(ctx, http.MethodPost, proxmoxTFAPath+url.PathEscape(username), url.Values{
		"type":              {proxmoxRecoveryID},
		proxmoxFormPassword: {password},
	})
	if err != nil {
		return nil, fmt.Errorf("generate recovery keys: %w", err)
	}

	var added struct {
		Recovery []string `json:"recovery"`
	}
	if err := decodeData(data, &added); err != nil || len(added.Recovery) == 0 {
		return nil, fmt.Errorf("generate recovery keys: %w", ErrUnsupportedTFA)
	}

	return added.Recovery, nil
}

func listFactors(ctx context.Context, rest proxmoxRESTClient, userPath string) ([]string, error) {
	data, err := rest.do(ctx, http.MethodGet, userPath, nil)
	if err != nil {
		return nil, fmt.Errorf("list second factors: %w", err)
	}

	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("decode second factors: %w", err)
	}

	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = entry.ID
	}

	return ids, nil
}

// deleteFactor removes one entry as actor, whose password Proxmox asks for.
func deleteFactor(ctx context.Context, rest proxmoxRESTClient, userPath, id, actor, password string) error {
	// DELETE puts parameters in the URL, and root@pam needs no password.
	params := url.Values{}
	if actor != "root@pam" {
		params.Set(proxmoxFormPassword, password)
	}

	_, err := rest.do(ctx, http.MethodDelete, userPath+"/"+url.PathEscape(id), params)
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*RejectionError](err); ok {
		return fmt.Errorf("delete second factor: %w", err)
	}

	// DELETE takes the password in the query string, and transport errors
	// quote the whole URL: never wrap them.
	return fmt.Errorf("delete second factor: %w", ErrUnreachable)
}

// ResetTOTP removes every second factor of target, signed in as a Proxmox
// administrator. Leaving recovery or WebAuthn entries behind would keep the
// account challenged with a factor PVMSS cannot answer.
func (p Proxmox) ResetTOTP(ctx context.Context, admin, adminPassword, adminCode, target string) error {
	adminRest, err := p.adminSession(ctx, admin, adminPassword, adminCode)
	if err != nil {
		return err
	}

	userPath := proxmoxTFAPath + url.PathEscape(target)

	ids, err := listFactors(ctx, adminRest, userPath)
	if err != nil {
		return err
	}

	if len(ids) == 0 {
		return ErrNoTOTP
	}

	// Too many wrong codes lock the account. Unlock first: Proxmox answers
	// "no such user" once the last factor is deleted.
	if _, err := adminRest.do(ctx, http.MethodPut, "/access/users/"+url.PathEscape(target)+"/unlock-tfa", nil); err != nil {
		return fmt.Errorf("unlock second factor: %w", err)
	}

	for _, id := range ids {
		if err := deleteFactor(ctx, adminRest, userPath, id, admin, adminPassword); err != nil {
			return err
		}
	}

	return nil
}

func (p Proxmox) adminSession(ctx context.Context, admin, password, code string) (proxmoxRESTClient, error) {
	rest, err := p.userSession(ctx, admin, password, code)
	if errors.Is(err, ErrTOTPCodeRequired) {
		err = ErrAdminTOTPRequired
	}

	return rest, err
}

func (p Proxmox) userSession(ctx context.Context, username, password, code string) (proxmoxRESTClient, error) {
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, username, password, "")
	if challenge, ok := errors.AsType[*TOTPChallengeError](err); ok {
		if code == "" {
			return proxmoxRESTClient{}, ErrTOTPCodeRequired
		}

		ticket, csrf, err = proxmoxTicketAuth(ctx, rest, username, tfaResponse(code), challenge.ticket)
	}

	if err != nil {
		return proxmoxRESTClient{}, err
	}

	return rest.withTicket(ticket, csrf), nil
}
