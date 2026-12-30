package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"pvmss/server/internal/store"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// setupAccountCreatedBy marks the local account created through the setup
// wizard. When no ADMIN_PASSWORD_HASH is configured it is the only identity
// allowed to manage local accounts (see AdminAccounts.requireOwner).
const setupAccountCreatedBy = "setup"

type setupAdminRequest struct {
	// Code is the one-time setup code; ignored for an administrator session.
	Code     string `json:"code"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// setupStatusDTO is the GET /api/v1/setup response: which wizard steps the
// first-run page still has to complete.
type setupStatusDTO struct {
	// Required is true while no cluster exists - the application cannot serve
	// any VM surface until the first one is registered.
	Required bool `json:"required"`
	// NeedsAdmin is true while the instance has no administrator of its own:
	// no ADMIN_PASSWORD_HASH bootstrap and no local account. A Proxmox
	// administrator could still sign in, so NeedsAdmin alone does not set
	// Required.
	NeedsAdmin bool `json:"needsAdmin"`
	// NeedsCluster is true while the clusters table has no active row.
	NeedsCluster bool `json:"needsCluster"`
}

// Setup serves the pre-configuration status endpoint and the one-shot first
// administrator creation. It is public (pre-auth) by design: a fresh install
// has no session to authenticate with. Every write self-guards on the live
// database state, so the surface closes itself once setup completes.
type Setup struct {
	store        *store.Store
	hasBootstrap bool
	log          *slog.Logger
	// code proves that an anonymous caller can read the server output.
	code     string
	codeOut  io.Writer
	announce sync.Once
	// mu serializes needsAdmin+create so two concurrent first requests cannot
	// both slip an account through the one-shot window.
	mu sync.Mutex
}

// NewSetup builds the handler. hasBootstrap reports whether
// ADMIN_PASSWORD_HASH is configured - the env-seeded owner counts as an
// existing administrator for the NeedsAdmin check. The setup code is printed on
// codeOut. Build one Setup per process: each one draws its own code.
func NewSetup(st *store.Store, hasBootstrap bool, codeOut io.Writer, log *slog.Logger) *Setup {
	return &Setup{store: st, hasBootstrap: hasBootstrap, log: log, code: newSetupCode(), codeOut: codeOut}
}

// AnnounceCode prints the setup code when the first administrator can be
// created anonymously. Call it at startup.
func (handler *Setup) AnnounceCode(ctx context.Context) error {
	_, err := handler.status(ctx)
	return err
}

// ServeStatus handles GET /api/v1/setup.
func (handler *Setup) ServeStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", msgMethodNotAllowed)
		return
	}

	status, err := handler.status(r.Context())
	if err != nil {
		SetErrorMsg(w, "read setup status failed", err)
		writeAPIError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)

		return
	}

	writeJSON(w, http.StatusOK, status)
}

// needsAdmin reports whether the instance still lacks any administrator:
// no bootstrap owner from the environment and no local account row.
func (handler *Setup) needsAdmin(ctx context.Context) (bool, error) {
	if handler.hasBootstrap {
		return false, nil
	}

	count, err := handler.store.CountLocalAccounts(ctx)
	if err != nil {
		return false, err
	}

	return count == 0, nil
}

// isAdminWrite reports whether r carries an administrator session and its
// CSRF token. A nil sessions fails closed.
func isAdminWrite(sessions *Auth, r *http.Request) bool {
	if sessions == nil {
		return false
	}

	identity, err := sessions.Principal(r)
	if err != nil || !identity.IsAdmin {
		return false
	}

	token, err := sessions.CSRFToken(r)

	return err == nil && constantTimeEqual(token, r.Header.Get(csrfTokenHeader))
}

// mayCreateAdmin allows an administrator session, or the setup code on an
// instance with no cluster: once one exists, its administrators can sign in and
// must do so first. It writes the refusal itself.
func (handler *Setup) mayCreateAdmin(w http.ResponseWriter, r *http.Request, sessions *Auth, code string) bool {
	if isAdminWrite(sessions, r) {
		return true
	}

	clusters, err := handler.store.ListClusterSummaries(r.Context())
	if err != nil {
		SetErrorMsg(w, "read setup status failed", err)
		writeAPIError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)

		return false
	}

	if len(clusters) > 0 {
		writeAPIError(w, http.StatusForbidden, "admin_required", "sign in as an administrator first")
		return false
	}

	if !constantTimeEqual(normalizeSetupCode(handler.code), normalizeSetupCode(code)) {
		writeAPIError(w, http.StatusForbidden, "invalid_setup_code", "the setup code printed in the server output is required")
		return false
	}

	return true
}

// ServeCreateAdmin handles POST /api/v1/setup/admin: one-shot creation of
// the first local administrator on an instance that has none. It is anonymous,
// with the setup code, only while no cluster exists, and closes itself
// as soon as any local or bootstrap administrator exists.
func (handler *Setup) ServeCreateAdmin(w http.ResponseWriter, r *http.Request) {
	handler.serveCreateAdmin(w, r, nil, 0)
}

func (handler *Setup) serveCreateAdmin(w http.ResponseWriter, r *http.Request, sessions *Auth, hops int) {
	handler.mu.Lock()
	defer handler.mu.Unlock()

	needsAdmin, err := handler.needsAdmin(r.Context())
	if err != nil {
		SetErrorMsg(w, "read setup status failed", err)
		writeAPIError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)

		return
	}

	if !needsAdmin {
		writeAPIError(w, http.StatusForbidden, "setup_complete", "an administrator already exists")
		return
	}

	var request setupAdminRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "invalid account request")
		return
	}

	if !handler.mayCreateAdmin(w, r, sessions, request.Code) {
		return
	}

	username, err := validateLocalUsername(request.Username)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_username", err.Error())
		return
	}

	if err := validatePassword(request.Password); err != nil {
		writeAPIError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(request.Password), bcrypt.DefaultCost)
	if err != nil {
		SetErrorMsg(w, "hash setup account password failed", err)
		writeAPIError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)

		return
	}

	now := time.Now().UTC()

	account := store.LocalAccount{Username: username, PasswordHash: string(hash), CreatedAt: now, UpdatedAt: now, CreatedBy: setupAccountCreatedBy}
	if _, err := handler.store.CreateLocalAccount(r.Context(), account); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			writeAPIError(w, http.StatusConflict, "username_taken", "a local account with that username already exists")
			return
		}

		SetErrorMsg(w, "create setup account failed", err)
		writeAPIError(w, http.StatusInternalServerError, codeInternalError, msgInternalServerError)

		return
	}

	handler.store.RecordAdminAction(r.Context(), setupAccountCreatedBy, "setup.admin.create", "local_account", username, store.AuditDetail("first administrator created through setup"), clientIP(r, hops))

	writeJSON(w, http.StatusCreated, toLocalAccountDTO(account))
}

// status also prints the setup code the first time the instance is open to an
// anonymous creation, which can happen after startup if the last cluster is removed.
func (handler *Setup) status(ctx context.Context) (setupStatusDTO, error) {
	rows, err := handler.store.ListClusterSummaries(ctx)
	if err != nil {
		return setupStatusDTO{}, err
	}

	needsAdmin, err := handler.needsAdmin(ctx)
	if err != nil {
		return setupStatusDTO{}, err
	}

	needsCluster := len(rows) == 0
	if needsAdmin && needsCluster {
		handler.announce.Do(func() { printSetupCode(handler.codeOut, handler.code) })
	}

	return setupStatusDTO{Required: needsCluster, NeedsAdmin: needsAdmin, NeedsCluster: needsCluster}, nil
}
