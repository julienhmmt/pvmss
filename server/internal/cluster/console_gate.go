package cluster

import (
	"context"
	"sync"
	"time"
)

// vncAuthTimeout bounds how long one console can hold back the VM's others.
const vncAuthTimeout = 10 * time.Second

// vncAuthGate lets one graphical console per VM connect at a time. A VM has a
// single VNC password, which Proxmox replaces on every connection: a second
// one would break the first while it is still authenticating.
var vncAuthGate keyedGate

// keyedGate is a mutex per key whose wait ends with the caller's context. It
// keeps one small channel per key for the life of the process.
type keyedGate struct {
	slots sync.Map // string -> chan struct{}
}

// acquire waits for the key. The returned release may be called more than once.
func (g *keyedGate) acquire(ctx context.Context, key string) (release func(), err error) {
	value, _ := g.slots.LoadOrStore(key, make(chan struct{}, 1))
	slot, _ := value.(chan struct{})

	select {
	case slot <- struct{}{}:
		return sync.OnceFunc(func() { <-slot }), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
