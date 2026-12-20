package httpapi

import (
	"testing"
	"time"
)

func TestTOTPDeadline(t *testing.T) {
	t.Parallel()

	var challenges challengeStore

	deadline := time.Now().Add(2 * time.Minute)

	id := challenges.add(pendingLogin{expires: deadline})
	if _, ok := challenges.take(id, deadline); ok {
		t.Fatal("accepted expired challenge")
	}
}
