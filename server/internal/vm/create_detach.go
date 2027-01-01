package vm

import (
	"context"
	"errors"
	"time"
)

// CreateConfigMargin is the time left for the steps after a clone (hardware,
// address, login, disks, start) on top of MaxCreateTaskWait.
const CreateConfigMargin = 2 * time.Minute

// ErrShuttingDown means PVMSS is stopping and takes no new creation.
var ErrShuttingDown = errors.New("server is shutting down")

// ShutdownHold makes the server shutdown wait for the caller. The returned
// context ends when the caller must stop; release ends the hold. ok is false
// when the shutdown has already begun.
type ShutdownHold func() (shutdown context.Context, release func(), ok bool)

// detachCreate returns the context a creation runs on once its name and quota
// are reserved. The user leaving the page cannot cancel it: only its time limit
// and the server shutdown can, the latter with ErrShuttingDown as its cause. The
// caller must call done when the creation ends.
func detachCreate(ctx context.Context, hold ShutdownHold) (detached context.Context, done func(), err error) {
	shutdown, release, ok := context.Background(), func() {}, true
	if hold != nil {
		shutdown, release, ok = hold()
	}

	if !ok {
		return nil, nil, ErrShuttingDown
	}

	stoppable, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	detached, cancel := context.WithTimeout(stoppable, MaxCreateTaskWait+CreateConfigMargin)
	unwatch := context.AfterFunc(shutdown, func() { stop(ErrShuttingDown) })

	return detached, func() {
		unwatch()
		cancel()
		stop(nil)
		release()
	}, nil
}
