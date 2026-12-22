package httpapi

import (
	"context"
	"errors"
	"net/http"
	"pvmss/server/internal/auth"
	"pvmss/server/internal/cluster"
	"regexp"
	"strings"
	"time"
)

// totpSecret is the shape the Proxmox GUI generates: 32 base32 characters.
var totpSecret = regexp.MustCompile(`^[A-Z2-7]{32}$`)

const msgTOTPNeedsTLS = "totp needs tls certificate verification on this cluster"

var errTOTPNeedsTLS = errors.New(msgTOTPNeedsTLS)

type enrollTOTPRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Cluster  string `json:"cluster"`
	Realm    string `json:"realm"`
	Secret   string `json:"secret"`
	Code     string `json:"code"`
}

type enrollOwnTOTPRequest struct {
	Password string `json:"password"`
	Secret   string `json:"secret"`
	Code     string `json:"code"`
}

func validEnrollment(password, secret, code string) bool {
	return validPVEPassword(password) && totpSecret.MatchString(secret) && totpCode.MatchString(code)
}

// validPVEPassword mirrors the bounds Proxmox puts on the password parameter.
func validPVEPassword(password string) bool {
	return len(password) >= 5 && len(password) <= 64
}

// EnrollTOTP lets an account blocked by Require TOTP add its authenticator
// before it has a session. It checks a password, so it carries Login's guards.
func (h *Auth) EnrollTOTP(w http.ResponseWriter, r *http.Request) {
	var request enrollTOTPRequest
	if err := decodeJSON(w, r, &request); err != nil || !validEnrollment(request.Password, request.Secret, request.Code) {
		writeAuthError(w, http.StatusBadRequest, "invalid_request", "invalid enrollment request")
		return
	}

	username, err := normalizePVEUsername(strings.TrimSpace(request.Username), request.Realm)
	if err != nil || strings.TrimSpace(request.Username) == "" {
		writeAuthError(w, http.StatusBadRequest, "invalid_request", "invalid username")
		return
	}

	client, clusterName, err := h.loginClient(request.Cluster)
	if err != nil {
		SetErrorMsg(w, "select cluster for totp enrollment", err)
		writeAuthError(w, http.StatusBadRequest, "invalid_cluster", "unknown cluster")

		return
	}

	manager, required, ok := h.totpManager(w, r, client, clusterName)
	if !ok {
		return
	}

	if !required {
		SetError(w, errors.New("cluster does not require totp"))
		writeAuthError(w, http.StatusForbidden, "forbidden", "sign in to set up totp")

		return
	}

	key := pveFailureKey(clusterName, username)
	if h.pveFailures.exhausted(key, time.Now()) {
		writeAuthError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}

	result, err := authenticatePVE(r.Context(), client, username, request.Password, h.ownsManagedPool(r.Context(), clusterName, username))
	if _, pending := errors.AsType[*cluster.TOTPChallengeError](err); pending {
		err = cluster.ErrTOTPAlreadyEnabled
	}

	if err != nil {
		if errors.Is(err, cluster.ErrNotFound) {
			h.pveFailures.allow(key, time.Now())
			h.recordLoginFailed(r.Context(), username, clientIP(r, h.trustedProxyHops))
		}

		writeTOTPError(w, err)

		return
	}

	if h.refuseEnrollment(w, r, client, clusterName, result) {
		return
	}

	h.enroll(w, r, manager, pendingLogin{cluster: clusterName, username: result.Username}, request.Password, request.Secret, request.Code)
}

// OwnTOTPStatus tells the profile whether to offer the setup.
func (h *Auth) OwnTOTPStatus(w http.ResponseWriter, r *http.Request) {
	identity, err := h.sessions.Resolve(r.Context(), r)
	if err != nil {
		writeAuthError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	if identity.Provider != auth.ProviderPVE {
		writeAuthError(w, http.StatusBadRequest, "provider_unsupported", "totp is set up for proxmox accounts only")
		return
	}

	client, _, err := h.loginClient(identity.Cluster)
	if err != nil {
		SetErrorMsg(w, "select cluster for totp status", err)
		writeAuthError(w, http.StatusBadRequest, "invalid_cluster", "unknown cluster")

		return
	}

	manager, ok := client.(cluster.TOTPManager)
	if !ok {
		writeAuthError(w, http.StatusServiceUnavailable, "cluster_unavailable", msgClusterUnavailable)
		return
	}

	enabled, err := manager.HasTOTP(r.Context(), identity.Username)
	if err != nil {
		writeTOTPError(w, err)
		return
	}

	writeAuthJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
}

// EnrollOwnTOTP adds an authenticator to the signed-in Proxmox account.
func (h *Auth) EnrollOwnTOTP(w http.ResponseWriter, r *http.Request) {
	identity, err := h.sessions.Resolve(r.Context(), r)
	if err != nil {
		writeAuthError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	var request enrollOwnTOTPRequest
	if err := decodeJSON(w, r, &request); err != nil || !validEnrollment(request.Password, request.Secret, request.Code) {
		writeAuthError(w, http.StatusBadRequest, "invalid_request", "invalid enrollment request")
		return
	}

	if identity.Provider != auth.ProviderPVE {
		writeAuthError(w, http.StatusBadRequest, "provider_unsupported", "totp is set up for proxmox accounts only")
		return
	}

	client, clusterName, err := h.loginClient(identity.Cluster)
	if err != nil {
		SetErrorMsg(w, "select cluster for totp enrollment", err)
		writeAuthError(w, http.StatusBadRequest, "invalid_cluster", "unknown cluster")

		return
	}

	manager, _, ok := h.totpManager(w, r, client, clusterName)
	if !ok {
		return
	}

	key := pveFailureKey(clusterName, identity.Username)
	if h.pveFailures.exhausted(key, time.Now()) {
		writeAuthError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}

	h.enroll(w, r, manager, pendingLogin{cluster: clusterName, username: identity.Username}, request.Password, request.Secret, request.Code)
}

func (h *Auth) enroll(w http.ResponseWriter, r *http.Request, manager cluster.TOTPManager, account pendingLogin, password, secret, code string) {
	keys, err := manager.EnrollTOTP(r.Context(), account.username, password, secret, code)
	if err != nil {
		h.pveFailures.allow(pveFailureKey(account.cluster, account.username), time.Now())
		writeTOTPError(w, err)

		return
	}

	h.auditTOTP(r, account, "auth.totp_enrolled")
	writeRecoveryKeys(w, keys)
}

func writeRecoveryKeys(w http.ResponseWriter, keys []string) {
	if keys == nil {
		keys = []string{}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeAuthJSON(w, http.StatusOK, map[string][]string{"recoveryKeys": keys})
}

type recoveryKeysRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// GenerateRecoveryKeys replaces the signed-in Proxmox account's recovery keys.
func (h *Auth) GenerateRecoveryKeys(w http.ResponseWriter, r *http.Request) {
	identity, err := h.sessions.Resolve(r.Context(), r)
	if err != nil {
		writeAuthError(w, http.StatusUnauthorized, "unauthenticated", msgAuthRequired)
		return
	}

	var request recoveryKeysRequest
	if err := decodeJSON(w, r, &request); err != nil || !validPVEPassword(request.Password) || !loginCode.MatchString(request.Code) {
		writeAuthError(w, http.StatusBadRequest, "invalid_request", "invalid recovery keys request")
		return
	}

	if identity.Provider != auth.ProviderPVE {
		writeAuthError(w, http.StatusBadRequest, "provider_unsupported", "totp is set up for proxmox accounts only")
		return
	}

	client, clusterName, err := h.loginClient(identity.Cluster)
	if err != nil {
		SetErrorMsg(w, "select cluster for recovery keys", err)
		writeAuthError(w, http.StatusBadRequest, "invalid_cluster", "unknown cluster")

		return
	}

	manager, _, ok := h.totpManager(w, r, client, clusterName)
	if !ok {
		return
	}

	key := pveFailureKey(clusterName, identity.Username)
	if h.pveFailures.exhausted(key, time.Now()) {
		writeAuthError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}

	keys, err := manager.GenerateRecoveryKeys(r.Context(), identity.Username, request.Password, request.Code)
	if err != nil {
		if errors.Is(err, cluster.ErrNotFound) {
			h.pveFailures.allow(key, time.Now())
		}

		writeTOTPError(w, err)

		return
	}

	h.auditTOTP(r, pendingLogin{cluster: clusterName, username: identity.Username}, "auth.recovery_keys_generated")
	writeRecoveryKeys(w, keys)
}

// totpManager resolves the cluster's enrollment client and refuses links whose
// certificate is not verified. required reports the cluster's policy.
func (h *Auth) totpManager(w http.ResponseWriter, r *http.Request, client cluster.Client, clusterName string) (manager cluster.TOTPManager, required, ok bool) {
	manager, ok = client.(cluster.TOTPManager)
	if !ok || !h.isClusterAvailable(clusterName) {
		writeAuthError(w, http.StatusServiceUnavailable, "cluster_unavailable", msgClusterUnavailable)
		return nil, false, false
	}

	if h.clusterStore == nil {
		return manager, false, true
	}

	verified, required, err := totpPolicy(r.Context(), h, clusterName)
	if err != nil {
		SetErrorMsg(w, "read cluster totp policy", err)
		writeAuthError(w, http.StatusInternalServerError, "internal_error", msgInternalServerError)

		return nil, false, false
	}

	if !verified {
		SetError(w, errTOTPNeedsTLS)
		writeAuthError(w, http.StatusConflict, "totp_requires_tls", msgTOTPNeedsTLS)

		return nil, false, false
	}

	return manager, required, true
}

func totpPolicy(ctx context.Context, h *Auth, clusterName string) (verified, required bool, err error) {
	row, err := h.clusterStore.GetClusterSummary(ctx, clusterName)
	if err != nil {
		return false, false, err
	}

	return !row.TLSInsecureSkipVerify, row.RequireTOTP, nil
}

// writeTOTPError maps enrollment and reset failures to client codes.
func writeTOTPError(w http.ResponseWriter, err error) {
	SetErrorMsg(w, "totp request failed", err)

	_, rejected := errors.AsType[*cluster.RejectionError](err)

	switch {
	case errors.Is(err, cluster.ErrUnsupportedTFA):
		writeAuthError(w, http.StatusConflict, "totp_unsupported", "unsupported second factor")
	case errors.Is(err, cluster.ErrTOTPAlreadyEnabled):
		writeAuthError(w, http.StatusConflict, "totp_already_enabled", "a second factor is already set up")
	case errors.Is(err, cluster.ErrInvalidTOTPCode):
		writeAuthError(w, http.StatusBadRequest, "totp_invalid_code", "invalid totp code")
	case errors.Is(err, cluster.ErrTOTPCodeRequired):
		writeAuthError(w, http.StatusBadRequest, "totp_code_required", "enter a totp code or a recovery key")
	case errors.Is(err, cluster.ErrAdminTOTPRequired):
		writeAuthError(w, http.StatusBadRequest, "totp_code_required", "enter the administrator's totp code")
	case errors.Is(err, cluster.ErrNoTOTP):
		writeAuthError(w, http.StatusConflict, "totp_not_enabled", "this account has no second factor")
	case errors.Is(err, cluster.ErrNotFound):
		writeAuthError(w, http.StatusUnauthorized, "invalid_credentials", msgInvalidCredentials)
	case rejected:
		writeAuthError(w, http.StatusBadGateway, "proxmox_rejected", "proxmox refused the request")
	default:
		writeAuthError(w, http.StatusBadGateway, "cluster_unavailable", msgClusterUnavailable)
	}
}
