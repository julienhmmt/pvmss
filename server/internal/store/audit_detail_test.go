package store_test

import (
	"encoding/json"
	"pvmss/server/internal/store"
	"testing"
)

func TestAuditDetail(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		summary string
		changes []any
		want    string
	}{
		{"no changes", "vm not found", nil, `{"changes":[],"summary":"vm not found"}`},
		{"quoted name", `pool "a"`, []any{map[string]any{"used": 1}}, `{"changes":[{"used":1}],"summary":"pool \"a\""}`},
		{"change that cannot encode", "kept", []any{func() {}}, `{"changes":[],"summary":"kept"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := store.AuditDetail(tc.summary, tc.changes...)
			if got != tc.want {
				t.Fatalf("detail = %s, want %s", got, tc.want)
			}

			if !json.Valid([]byte(got)) {
				t.Fatalf("detail is not valid JSON: %s", got)
			}
		})
	}
}
