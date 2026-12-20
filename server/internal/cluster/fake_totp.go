package cluster

import "context"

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
func (fake Fake) EnrollTOTP(_ context.Context, username, password, _, code string) error {
	state := fake.stateOrDefault()
	if fake.unavailable() {
		return ErrUnreachable
	}

	state.identMu.Lock()
	defer state.identMu.Unlock()

	identity, ok := state.identities[username]
	if !ok || password != identity.password {
		return ErrNotFound
	}

	if fake.totpCodeFor(state, username) != "" {
		return ErrTOTPAlreadyEnabled
	}

	if state.totp == nil {
		state.totp = map[string]string{}
	}

	state.totp[username] = code

	return nil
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

	return nil
}
