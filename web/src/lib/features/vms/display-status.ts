import type { TaskOutcome } from '#lib/features/tasks/task-outcome-ledger.svelte.js';
import type { VmStatus } from './list.svelte';
import type { VmAction } from './detail.svelte';
import type { TrackedTask } from '#lib/features/tasks/tasks.svelte.js';
import { m } from '#lib/paraglide/messages.js';

/**
 * The end-user-facing machine states (DESIGN.md §7). These are not
 * server enum values - they are derived client-side from the server status,
 * in-flight power actions, the task tray (vm_create), and a session-scoped
 * outcome ledger. See {@link displayStatus}.
 */
export type MachineDisplayStatus =
	| 'running'
	| 'stopped'
	| 'paused'
	| 'provisioning'
	| 'starting'
	| 'stopping'
	| 'failed';

/** The minimum a caller must provide for the derivation to inspect. */
export interface MachineDisplayInput {
	cluster: string;
	vmid: number;
	/** Server-reported status - the floor; never fabricated. */
	status: VmStatus;
}

/** In-flight vm_create tasks (read from the task tray). A task present here
 *  is in flight - the tray removes terminal tasks, so presence ⇒ running. */
export interface TaskTraySnapshot {
	tasks: readonly TrackedTask[];
}

/** A reload clears the session record of failed VM creation tasks. */
export interface TaskOutcomeLedger {
	get(cluster: string, vmid: number): TaskOutcome | undefined;
}

export interface DisplayStatusDeps {
	/** In-flight vm_create tasks (the tray). */
	tray: TaskTraySnapshot;
	/** Session ledger of failed creations. Optional - callers
	 *  that only render running / stopped (e.g. admin views) may omit it. */
	ledger?: TaskOutcomeLedger;
	/** In-flight power action for this VM, if any. The list passes its
	 *  per-row map; the detail passes its single in-flight kind. */
	inFlightAction?: VmAction | null;
}

/** Power actions that mean "the VM is heading toward running". */
const STARTING_ACTIONS: ReadonlySet<VmAction> = new Set(['start', 'reboot', 'reset', 'resume']);

/** Power actions that mean "the VM is heading toward stopped". */
const STOPPING_ACTIONS: ReadonlySet<VmAction> = new Set(['shutdown', 'stop']);

/**
 * Derives the end-user display status from the available signals, in
 * priority order:
 *
 * 1. In-flight power action → `starting` / `stopping` (the VM is actively
 *    transitioning; this wins over a stale server status).
 * 2. In-flight `vm_create` or `vm_clone` task → `provisioning`.
 * 3. Session outcome ledger → `failed` (only when the VM is
 *    not running - a live VM is connectable regardless of a stale
 *    creation-time outcome).
 * 4. Server status floor (`running` / `paused` / `stopped`).
 */
export function displayStatus(vm: MachineDisplayInput, deps: DisplayStatusDeps): MachineDisplayStatus {
	const { tray, ledger, inFlightAction = null } = deps;

	if (inFlightAction !== null) {
		if (STARTING_ACTIONS.has(inFlightAction)) return 'starting';
		if (STOPPING_ACTIONS.has(inFlightAction)) return 'stopping';
	}

	const hasCreateTask = tray.tasks.some(
		(task) => task.cluster === vm.cluster && task.vmid === vm.vmid && (task.kind === 'vm_create' || task.kind === 'vm_clone')
	);
	if (hasCreateTask) return 'provisioning';

	// A polling timeout can record a failure even when the VM starts successfully.
	if (vm.status !== 'running' && ledger?.get(vm.cluster, vm.vmid) === 'failed') return 'failed';

	if (vm.status === 'paused') return 'paused';
	return vm.status === 'running' ? 'running' : 'stopped';
}

/**
 * A machine is connectable only when it is running AND has a reported
 * address. The UI never fabricates an address (DESIGN.md §7 "No guessed
 * addresses"). On the list, where the DTO carries no address, this returns
 * false and the row falls back to "View details" - honest, not a guess.
 */
export function canConnect(status: MachineDisplayStatus, address: string | undefined | null): boolean {
	return status === 'running' && Boolean(address);
}

/** The Pill tones a machine status may take. */
export type MachineStatusTone = 'ok' | 'off' | 'warn' | 'error';

/**
 * The single vocabulary for machine states (issue-tracker:
 * ui-review-remediation/01). Tone mapping:
 *   running       → ok
 *   stopped       → off
 *   paused        → warn
 *   provisioning  → warn
 *   starting      → warn
 *   stopping      → warn
 *   failed        → error
 * Labels come from the canonical `machine.status.*` key set - the same words
 * on the list, the detail page and the search results, in every locale.
 * `VmStatus` (running / stopped / paused) is a subset of
 * `MachineDisplayStatus`, so server-status callers can pass it directly.
 */
const MACHINE_STATUS_VIEW: Record<MachineDisplayStatus, { tone: MachineStatusTone; label: () => string }> = {
	running: { tone: 'ok', label: () => m['machine.status.running']() },
	stopped: { tone: 'off', label: () => m['machine.status.stopped']() },
	paused: { tone: 'warn', label: () => m['machine.status.paused']() },
	provisioning: { tone: 'warn', label: () => m['machine.status.provisioning']() },
	starting: { tone: 'warn', label: () => m['machine.status.starting']() },
	stopping: { tone: 'warn', label: () => m['machine.status.stopping']() },
	failed: { tone: 'error', label: () => m['machine.status.failed']() }
};

export function machineStatusView(status: MachineDisplayStatus): { tone: MachineStatusTone; label: () => string } {
	return MACHINE_STATUS_VIEW[status];
}
