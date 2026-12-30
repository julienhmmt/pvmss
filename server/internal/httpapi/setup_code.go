package httpapi

import (
	"crypto/rand"
	"fmt"
	"io"
	"strings"
)

const (
	setupCodeGroups    = 3
	setupCodeGroupSize = 4
)

// newSetupCode draws a one-time code such as ABCD-EFGH-2345: 60 random bits,
// out of reach behind the sign-in rate limit.
func newSetupCode() string {
	text := rand.Text()

	groups := make([]string, 0, setupCodeGroups)
	for i := range setupCodeGroups {
		groups = append(groups, text[i*setupCodeGroupSize:(i+1)*setupCodeGroupSize])
	}

	return strings.Join(groups, "-")
}

// normalizeSetupCode ignores case, spaces and dashes in a typed code.
func normalizeSetupCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
}

// printSetupCode writes the code outside the logger on purpose: it must stay
// visible whatever LOG_LEVEL and LOG_OUTPUT are, and never reach the syslog sink.
func printSetupCode(out io.Writer, code string) {
	_, _ = fmt.Fprintf(out, "\nPVMSS setup code: %s\nEnter it on the setup page to create the administrator. It changes at each restart.\n\n", code)
}
