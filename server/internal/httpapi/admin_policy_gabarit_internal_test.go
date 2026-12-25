package httpapi

import (
	"pvmss/server/internal/policy"
	"reflect"
	"testing"
)

// A limit added to policy.Gabarit must reach every list built from it: the
// JSON names, the values used by patches, and the audit of a change.
func TestGabaritFields_CoverEveryLimit(t *testing.T) {
	t.Parallel()

	var fields gabaritFields[int]

	shape := reflect.TypeFor[gabaritFields[int]]()
	values := fields.values()

	if len(values) != shape.NumField() || len(gabaritFieldNames) != shape.NumField() {
		t.Fatalf("values = %d, names = %d, want %d", len(values), len(gabaritFieldNames), shape.NumField())
	}

	for i := range values {
		*values[i] = i + 1

		if got := shape.Field(i).Tag.Get("json"); got != gabaritFieldNames[i] {
			t.Errorf("name %d = %q, want the JSON name %q", i, gabaritFieldNames[i], got)
		}

		if got := reflect.ValueOf(fields).Field(i).Int(); got != int64(i+1) {
			t.Errorf("values()[%d] does not point at %s", i, shape.Field(i).Name)
		}
	}

	changes := policyChangeDiff(policy.Settings{}, policy.Settings{Gabarit: policy.Gabarit(fields)})
	if len(changes) != shape.NumField() {
		t.Errorf("audited changes = %d, want %d", len(changes), shape.NumField())
	}
}

func TestApplyGabaritPatch_KeepsMissingFields(t *testing.T) {
	t.Parallel()

	cores, lease := 8, 0
	gabarit := policy.Gabarit{MaxSockets: 2, MaxCores: 4, LeaseDays: 30}

	applyGabaritPatch(&gabarit, &gabaritFields[*int]{MaxCores: &cores, LeaseDays: &lease})

	if want := (policy.Gabarit{MaxSockets: 2, MaxCores: 8}); gabarit != want {
		t.Errorf("gabarit = %+v, want %+v", gabarit, want)
	}
}
