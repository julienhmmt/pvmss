package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
)

func (fake Fake) totpCodeFor(state *fakeState, username string) string {
	if fake.TOTPCode != "" {
		return fake.TOTPCode
	}

	return state.totp[username]
}

// HasTOTP implements TOTPManager.
func (fake Fake) HasTOTP(_ context.Context, username string) (bool, error) {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return false, ErrUnreachable
	}

	state.identMu.RLock()
	defer state.identMu.RUnlock()

	return fake.totpCodeFor(state, username) != "", nil
}

// EnrollTOTP keeps the confirmation code as the account's accepted code: the
// fake does not compute time-based codes.
func (fake Fake) EnrollTOTP(_ context.Context, username, password, _, code string) ([]string, error) {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return nil, ErrUnreachable
	}

	state.identMu.Lock()
	defer state.identMu.Unlock()

	identity, ok := state.identities[username]
	if !ok || password != identity.password {
		return nil, ErrNotFound
	}

	if fake.totpCodeFor(state, username) != "" {
		return nil, ErrTOTPAlreadyEnabled
	}

	if state.totp == nil {
		state.totp = map[string]string{}
	}

	state.totp[username] = code

	return state.newRecoveryKeys(username), nil
}

// GenerateRecoveryKeys implements TOTPManager.
func (fake Fake) GenerateRecoveryKeys(_ context.Context, username, password, code string) ([]string, error) {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return nil, ErrUnreachable
	}

	state.identMu.Lock()
	defer state.identMu.Unlock()

	identity, ok := state.identities[username]
	if !ok || password != identity.password {
		return nil, ErrNotFound
	}

	if fake.totpCodeFor(state, username) == "" {
		return nil, ErrNoTOTP
	}

	if code == "" {
		return nil, ErrTOTPCodeRequired
	}

	if !fake.useCode(state, username, code) {
		return nil, ErrNotFound
	}

	return state.newRecoveryKeys(username), nil
}

// useCode accepts the TOTP code, or consumes a recovery key. identMu is held.
func (fake Fake) useCode(state *fakeState, username, code string) bool {
	want := fake.totpCodeFor(state, username)
	if want == "" {
		return false
	}

	if code == want {
		return true
	}

	i := slices.Index(state.recovery[username], code)
	if i < 0 {
		return false
	}

	state.recovery[username] = slices.Delete(slices.Clone(state.recovery[username]), i, i+1)

	return true
}

// newRecoveryKeys stores ten keys in Proxmox's format. identMu is held.
func (state *fakeState) newRecoveryKeys(username string) []string {
	keys := make([]string, 10)

	for i := range keys {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		h := hex.EncodeToString(raw)
		keys[i] = h[:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:]
	}

	if state.recovery == nil {
		state.recovery = map[string][]string{}
	}

	state.recovery[username] = keys

	return slices.Clone(keys)
}

// ResetTOTP implements TOTPManager for a fake administrator.
func (fake Fake) ResetTOTP(_ context.Context, admin, adminPassword, adminCode, target string) error {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return ErrUnreachable
	}

	state.identMu.Lock()
	defer state.identMu.Unlock()

	identity, ok := state.identities[admin]
	if !ok || adminPassword != identity.password || !identity.isAdmin {
		return ErrNotFound
	}

	if want := fake.totpCodeFor(state, admin); want != "" && adminCode != want {
		if adminCode == "" {
			return ErrAdminTOTPRequired
		}

		return ErrNotFound
	}

	if state.totp[target] == "" {
		return ErrNoTOTP
	}

	delete(state.totp, target)
	delete(state.recovery, target)

	return nil
}
