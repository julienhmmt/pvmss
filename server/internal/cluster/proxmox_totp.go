package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// TOTPManager enrolls and removes second factors. Proxmox refuses API tokens
// for both, so each call signs in with the person's own password.
type TOTPManager interface {
	// HasTOTP reports whether the account already has a second factor.
	HasTOTP(ctx context.Context, username string) (bool, error)
	EnrollTOTP(ctx context.Context, username, password, secret, code string) error
	ResetTOTP(ctx context.Context, admin, adminPassword, adminCode, target string) error
}

// Errors of the enrollment and reset flows.
var (
	ErrTOTPAlreadyEnabled = errors.New("account already has a second factor")
	ErrInvalidTOTPCode    = errors.New("proxmox rejected the totp code")
	ErrAdminTOTPRequired  = errors.New("the proxmox administrator needs a totp code")
	ErrNoTOTP             = errors.New("account has no second factor")
)

const proxmoxTFAPath = "/access/tfa/"

// TOTPURI builds the otpauth URI the Proxmox GUI would build for this secret.
func TOTPURI(username, secret string) string {
	return "otpauth://totp/PVMSS:" + url.PathEscape(username) + "?secret=" + url.QueryEscape(secret) +
		"&period=30&digits=6&algorithm=SHA1&issuer=PVMSS"
}

// HasTOTP reads the factor list with the service token, which Proxmox allows.
func (p Proxmox) HasTOTP(ctx context.Context, username string) (bool, error) {
	rest := p.rest()

	data, err := rest.do(ctx, http.MethodGet, proxmoxTFAPath+url.PathEscape(username), nil)
	if err != nil {
		return false, fmt.Errorf("list second factors: %w", err)
	}

	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return false, fmt.Errorf("decode second factors: %w", err)
	}

	return len(entries) > 0, nil
}

// EnrollTOTP adds a TOTP factor to the caller's own account.
func (p Proxmox) EnrollTOTP(ctx context.Context, username, password, secret, code string) error {
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, username, password, "")
	if _, pending := errors.AsType[*TOTPChallengeError](err); pending || errors.Is(err, ErrUnsupportedTFA) {
		return ErrTOTPAlreadyEnabled
	}

	if err != nil {
		return err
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
		return fmt.Errorf("%w: %w", ErrInvalidTOTPCode, err)
	}

	return err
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

	data, err := adminRest.do(ctx, http.MethodGet, userPath, nil)
	if err != nil {
		return fmt.Errorf("list second factors: %w", err)
	}

	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("decode second factors: %w", err)
	}

	if len(entries) == 0 {
		return ErrNoTOTP
	}

	// Too many wrong codes lock the account. Unlock first: Proxmox answers
	// "no such user" once the last factor is deleted.
	if _, err := adminRest.do(ctx, http.MethodPut, "/access/users/"+url.PathEscape(target)+"/unlock-tfa", nil); err != nil {
		return fmt.Errorf("unlock second factor: %w", err)
	}

	// DELETE puts parameters in the URL, and root@pam needs no password.
	params := url.Values{}
	if admin != "root@pam" {
		params.Set(proxmoxFormPassword, adminPassword)
	}

	for _, entry := range entries {
		_, err := adminRest.do(ctx, http.MethodDelete, userPath+"/"+url.PathEscape(entry.ID), params)
		if err == nil {
			continue
		}

		if _, ok := errors.AsType[*RejectionError](err); ok {
			return fmt.Errorf("delete second factor: %w", err)
		}

		// DELETE takes the password in the query string, and transport errors
		// quote the whole URL: never wrap them.
		return fmt.Errorf("delete second factor: %w", ErrUnreachable)
	}

	return nil
}

func (p Proxmox) adminSession(ctx context.Context, admin, password, code string) (proxmoxRESTClient, error) {
	rest := p.rest()

	ticket, csrf, err := proxmoxTicketAuth(ctx, rest, admin, password, "")
	if challenge, ok := errors.AsType[*TOTPChallengeError](err); ok {
		if code == "" {
			return proxmoxRESTClient{}, ErrAdminTOTPRequired
		}

		ticket, csrf, err = proxmoxTicketAuth(ctx, rest, admin, "totp:"+code, challenge.ticket)
	}

	if err != nil {
		return proxmoxRESTClient{}, err
	}

	return rest.withTicket(ticket, csrf), nil
}
