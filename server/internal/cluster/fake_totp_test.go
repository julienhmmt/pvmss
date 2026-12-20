package cluster

import (
	"errors"
	"testing"
)

//nolint:paralleltest // serial: shared fake identities
func TestFake_ResetTOTP(t *testing.T) {
	ResetFake()
	t.Cleanup(ResetFake)

	fake := Fake{}
	ctx := t.Context()

	if _, err := fake.EnrollTOTP(ctx, "alice@pve", "pvmss-alice", "", "123456"); err != nil {
		t.Fatal(err)
	}

	if err := fake.ResetTOTP(ctx, "alice@pve", "pvmss-alice", "", "alice@pve"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-admin reset: %v", err)
	}
}
