package vm

import (
	"context"
	"fmt"
)

// EnableSerialDependencies contains the resolved VM write dependencies for the
// serial-console retrofit. Mirrors HardwareDependencies.
type EnableSerialDependencies struct {
	WriteTarget
}

// EnableSerialConsole provisions a socket-backed serial port (serial0) on an
// existing VM so the PVMSS Text/serial console becomes reachable for VMs
// created before serial0 was added at create time (commit 2d085e6c). It
// reuses Resolve() - the same ownership gate every write goes through
// - then writes through the cluster.Writer and refreshes the inventory so the
// VM's HasSerial flips without a poll cycle.
func EnableSerialConsole(ctx context.Context, deps EnableSerialDependencies) error {
	entity, err := deps.resolve()
	if err != nil {
		return err
	}

	if deps.Writer == nil {
		return ErrNotFound
	}

	if err := deps.Writer.EnableSerial(ctx, entity.Node, entity.VMID); err != nil {
		return fmt.Errorf("enable serial: %w", err)
	}

	deps.record(ctx, "serial_enable")

	return deps.refresh(ctx, "serial enable")
}
