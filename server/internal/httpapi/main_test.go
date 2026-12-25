package httpapi

import (
	"pvmss/server/internal/vm"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	// A create is followed in the background; it must not outlive the mock cluster of its test.
	vm.CreateTaskPoll = 5 * time.Millisecond
	vm.MaxCreateTaskWait = 500 * time.Millisecond
	createRefreshBackoff = []time.Duration{0, 5 * time.Millisecond, 5 * time.Millisecond}

	goleak.VerifyTestMain(m)
}
