package httpapi

import (
	"strings"
	"testing"
)

func TestNormalizeTemplateDescription(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "trims surrounding space", raw: "  golden image \n", want: "golden image"},
		{name: "empty clears the pin", raw: "   ", want: ""},
		{name: "exactly 1000 runes is allowed", raw: strings.Repeat("é", 1000), want: strings.Repeat("é", 1000)},
		{name: "1001 runes is refused", raw: strings.Repeat("é", 1001), wantErr: true},
		{name: "length counts runes, not bytes", raw: strings.Repeat("é", 999), want: strings.Repeat("é", 999)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := normalizeTemplateDescription(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}

			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
