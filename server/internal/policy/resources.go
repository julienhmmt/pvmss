package policy

import (
	"context"
	"errors"
	"pvmss/server/internal/cluster"
	"pvmss/server/internal/inventory"
	"slices"
	"time"
)

// ErrResourceQuota reports growth beyond a pool limit.
var ErrResourceQuota = errors.New("pool CPU or memory quota exceeded")

// ResourceUsage counts managed VMs at their configured size, including pending edits.
type ResourceUsage struct {
	MaxPoolVCPUs    int `json:"maxPoolVcpus"`
	MaxPoolMemoryMB int `json:"maxPoolMemoryMB"`
	UsedVCPUs       int `json:"usedVcpus"`
	UsedMemoryMB    int `json:"usedMemoryMB"`
}

func (q *Quota) countManaged(index *inventory.Index, pool string) {
	if index == nil {
		return
	}

	for _, m := range index.ByPool[pool] {
		if m.IsManaged() {
			q.Used++
			q.UsedVCPUs += vmVCPUs(m)
			q.UsedMemoryMB += int(m.MemoryTotal / cluster.MiB)
		}
	}
}

type reservation struct {
	id              uint64
	key, pool, name string
	vmid, cpu, ram  int
	until           time.Time
}

func (r reservation) current(index *inventory.Index) (int, int, bool) {
	if index != nil {
		for _, m := range index.ByPool[r.pool] {
			if m.IsManaged() && ((r.vmid == 0 && m.Name == r.name) || (r.vmid != 0 && m.VMID == r.vmid)) {
				return vmVCPUs(m), int(m.MemoryTotal / cluster.MiB), true
			}
		}
	}

	return 0, 0, false
}

// ReserveResources holds only growth missing from the projection. A clone
// may be visible before its final hardware or managed tag is applied.
func (s *Policy) ReserveResources(ctx context.Context, key, pool, name string, vmid, cpu, ram int, admin bool) (func(), error) {
	noop := func() {}
	if s == nil {
		return noop, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	q, index, err := s.poolUsageLocked(ctx, key, pool)
	if err != nil {
		return nil, err
	}

	if q.Unlimited() {
		return noop, nil
	}

	if index == nil && s.inventoryExpected() {
		return nil, ErrInventoryNotReady
	}

	r := reservation{key: key, pool: pool, name: name, vmid: vmid, cpu: cpu, ram: ram}

	c, m, _ := r.current(index)
	if !admin && (exceeds(q.MaxPoolVCPUs, q.UsedVCPUs, c, cpu) || exceeds(q.MaxPoolMemoryMB, q.UsedMemoryMB, m, ram)) {
		return nil, ErrResourceQuota
	}

	if cpu <= c && ram <= m {
		return noop, nil
	}

	return s.holdResourcesLocked(r), nil
}

// HoldResources keeps the size of a VM that Proxmox is already making, after a
// restart. It checks nothing: ReserveResources did.
func (s *Policy) HoldResources(key, pool, name string, vmid, cpu, ram int) func() {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.holdResourcesLocked(reservation{key: key, pool: pool, name: name, vmid: vmid, cpu: cpu, ram: ram})
}

// holdResourcesLocked adds one reservation and returns its release. Caller holds mu.
func (s *Policy) holdResourcesLocked(r reservation) func() {
	s.nextID++
	r.id, r.until = s.nextID, time.Now().Add(createReservationTTL)
	s.resources = append(s.resources, r)

	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.resources = slices.DeleteFunc(s.resources, func(p reservation) bool { return p.id == r.id })
	}
}

// Unlimited reports whether both resource limits are disabled.
func (q ResourceUsage) Unlimited() bool { return q.MaxPoolVCPUs == 0 && q.MaxPoolMemoryMB == 0 }

func exceeds(limit, used, current, target int) bool {
	return limit > 0 && (target <= 0 || target > current && target-current > limit-used)
}

func (s *Policy) addPending(q *ResourceUsage, key, pool string, index *inventory.Index, now time.Time) {
	s.resources = slices.DeleteFunc(s.resources, func(r reservation) bool {
		if now.After(r.until) {
			return true
		}

		if r.key != key || r.pool != pool {
			return false
		}

		c, m, found := r.current(index)
		if found && c == r.cpu && m == r.ram {
			return true
		}

		q.UsedVCPUs += max(0, r.cpu-c)
		q.UsedMemoryMB += max(0, r.ram-m)

		return false
	})
}

// BindResources follows a newly allocated VM by ID across subsequent renames.
func (s *Policy) BindResources(key, pool, name string, vmid int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, r := range s.resources {
		if r.vmid == 0 && r.key == key && r.pool == pool && r.name == name {
			s.resources[i].vmid = vmid
		}
	}
}

// poolUsageLocked accounts for pending growth against the same immutable
// projection used for the configured totals and the target VM's old size.
func (s *Policy) poolUsageLocked(ctx context.Context, key, pool string) (Quota, *inventory.Index, error) {
	q, _, err := s.poolLimits(ctx, key, pool)
	if err != nil {
		return Quota{}, nil, err
	}

	index, err := s.indexFor(key)
	if err != nil {
		return Quota{}, nil, err
	}

	q.countManaged(index, pool)

	if index != nil || !s.inventoryExpected() {
		s.addPending(&q.ResourceUsage, key, pool, index, time.Now())
	}

	return q, index, nil
}
