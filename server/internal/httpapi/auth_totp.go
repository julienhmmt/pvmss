package httpapi

import (
	"crypto/rand"
	"errors"
	"net/http"
	"pvmss/server/internal/cluster"
	"regexp"
	"sync"
	"time"
)

var (
	totpCode = regexp.MustCompile(`^[0-9]{6,8}$`)
	// loginCode also takes a recovery key, in the exact shape Proxmox issues.
	loginCode = regexp.MustCompile(`^([0-9]{6,8}|[0-9a-f]{4}(-[0-9a-f]{4}){3})$`)
)

type pendingLogin struct {
	cluster, username string
	challenge         *cluster.TOTPChallengeError
	expires           time.Time
	realmEpoch        int
}

type challengeStore struct {
	mu      sync.Mutex
	entries map[string]pendingLogin
}

// Consume before contacting Proxmox so concurrent submissions cannot both succeed.
func (s *challengeStore) take(id string, now time.Time) (pendingLogin, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[id]
	delete(s.entries, id)

	return entry, ok && now.Before(entry.expires)
}

func (s *challengeStore) add(entry pendingLogin) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.entries == nil {
		s.entries = make(map[string]pendingLogin)
	}

	now := time.Now()
	for id, p := range s.entries {
		if !now.Before(p.expires) {
			delete(s.entries, id)
		}
	}

	if len(s.entries) >= 1024 {
		return ""
	}

	id := rand.Text()
	s.entries[id] = entry

	return id
}

func (h *Auth) promptTOTP(w http.ResponseWriter, p pendingLogin) {
	if !time.Now().Before(p.expires) {
		expiredTOTP(w, errChallengeExpired)
		return
	}

	id := h.challenges.add(p)
	if id == "" {
		SetError(w, errors.New("too many pending totp logins"))

		writeAuthError(w, http.StatusTooManyRequests, "rate_limited", "too many pending logins")

		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeAuthJSON(w, http.StatusAccepted, map[string]string{"challengeId": id})
}

var errChallengeExpired = errors.New("unknown or expired totp challenge")

func expiredTOTP(w http.ResponseWriter, cause error) {
	SetErrorMsg(w, "totp login restart", cause)
	writeAuthError(w, http.StatusUnauthorized, "totp_expired", "restart login")
}

func (h *Auth) auditTOTP(r *http.Request, p pendingLogin, action string) {
	if h.clusterStore == nil {
		return
	}

	actor := p.username
	if p.challenge != nil {
		actor = p.challenge.Username
	}

	_ = h.clusterStore.RecordAdminAction(r.Context(), actor, action, "cluster", p.cluster, `{"changes":[]}`, clientIP(r, h.trustedProxyHops))
}
