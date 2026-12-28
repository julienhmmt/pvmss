import { del, get, post, put, ApiRequestError } from '#lib/shared/api/client.js';
import { m } from '#lib/paraglide/messages.js';
import { SvelteSet } from 'svelte/reactivity';
import type { TaskKind, TaskTrayStore } from '#lib/features/tasks/tasks.svelte.js';

export interface VmSnapshot {
	name: string;
	description: string;
	createdAt: string;
	vmstate: boolean;
}

/** Why the server refuses a snapshot, and for which disk when one is at fault. */
export interface SnapshotReason {
	code: string;
	disk?: string;
	storage?: string;
	format?: string;
}

/** What the VM can do now. `reasons` explain `canSnapshot`, `vmStateReasons` the RAM state. */
export interface VmSnapshotCapability {
	canSnapshot: boolean;
	canVMState: boolean;
	reasons: SnapshotReason[];
	vmStateReasons: SnapshotReason[];
}

/** The localized sentence for a refusal. An unknown code gets the generic one. */
export function snapshotReasonMessage(reason: SnapshotReason): string {
	const { code, disk = '', storage = '', format = '' } = reason;
	switch (code) {
		case 'disk_needs_qcow2':
			return m['vms.snapshots.blockedNeedsQcow2']({ disk, storage, format });
		case 'storage_unsupported':
			return m['vms.snapshots.blockedStorage']({ disk, storage });
		case 'vm_not_running':
			return m['vms.snapshots.createRamHint']();
		case 'vmstate_storage_unsupported':
			return m['vms.snapshots.blockedVmState']({ storage });
		default:
			return m['vms.snapshots.blockedCluster']();
	}
}

/** Automatic snapshot policy. `off` is stored only when the user keeps one. */
export type SnapshotFrequency = 'daily' | 'weekly' | 'off';

export interface VmSnapshotSchedule {
	frequency: SnapshotFrequency;
	retain: number;
	/** Empty until the first automatic snapshot has been taken. */
	lastRunAt: string;
	/** Failure code of the latest attempt, empty after a success. */
	lastFailure?: string;
	lastFailureAt?: string;
}

/** Name prefix the server gives scheduler-owned snapshots. */
export const AUTO_SNAPSHOT_PREFIX = 'pvmss-auto-';

interface SnapshotListResponse {
	snapshots: VmSnapshot[];
	maxSnapshots: number;
	/** Absent on older servers - callers fall back to the `!running` rule. */
	capability?: VmSnapshotCapability;
	/** Null when the VM has no automatic schedule. */
	schedule?: VmSnapshotSchedule | null;
}

interface SnapshotTaskResponse {
	cluster: string;
	vmid: number;
	name: string;
	upid: string;
}

export interface SnapshotConfigResponse {
	name: string;
	config: Record<string, string>;
}

/** One changed config key between the VM's current config and a snapshot's. */
export interface RollbackDiffEntry {
	key: string;
	before: string;
	after: string;
}

/** Owns live snapshot data and registers accepted writes with the global task tray. */
export class VmSnapshotsStore {
	readonly cluster: string;
	readonly vmid: number;
	readonly #tray: TaskTrayStore;
	snapshots = $state.raw<readonly VmSnapshot[]>([]);
	maxSnapshots = $state.raw<number | null>(null);
	capability = $state.raw<VmSnapshotCapability | null>(null);
	schedule = $state.raw<VmSnapshotSchedule | null>(null);
	scheduleSaving = $state.raw(false);
	scheduleError = $state.raw<string | null>(null);
	loading = $state.raw(false);
	inFlight = $state.raw(false);
	error = $state.raw<string | null>(null);
	readonly #basePath: string;
	readonly #schedulePath: string;

	constructor(cluster: string, vmid: number, tray: TaskTrayStore) {
		this.cluster = cluster;
		this.vmid = vmid;
		this.#tray = tray;
		this.#basePath = `/api/v1/vms/${encodeURIComponent(cluster)}/${vmid}/snapshots`;
		this.#schedulePath = `/api/v1/vms/${encodeURIComponent(cluster)}/${vmid}/snapshot-schedule`;
	}

	/** A silent load is a background refresh: no skeleton, no error banner. */
	async load(silent = false): Promise<void> {
		if (!silent) {
			this.loading = true;
			this.error = null;
		}
		try {
			const response = await get<SnapshotListResponse>(this.#basePath);
			this.snapshots = response.snapshots;
			this.maxSnapshots = response.maxSnapshots;
			this.capability = response.capability ?? null;
			this.schedule = response.schedule ?? null;
		} catch (error: unknown) {
			if (!silent) this.error = errorMessage(error, () => m['vms.snapshots.errorLoad']());
		} finally {
			if (!silent) this.loading = false;
		}
	}

	async create(name: string, description: string, vmstate: boolean): Promise<boolean> {
		return this.dispatch('vm_snapshot_create', name, () => post<SnapshotTaskResponse>(this.#basePath, { name, description, vmstate }));
	}

	async rollback(name: string): Promise<boolean> {
		return this.dispatch('vm_snapshot_rollback', name, () => post<SnapshotTaskResponse>(`${this.#basePath}/${encodeURIComponent(name)}/rollback`));
	}

	async delete(name: string): Promise<boolean> {
		return this.dispatch('vm_snapshot_delete', name, () => del<SnapshotTaskResponse>(`${this.#basePath}/${encodeURIComponent(name)}`));
	}

	/** Diffs a snapshot's stored config against the VM's current config so a
	 *  rollback can be previewed before it happens (ticket 08). `name` may be
	 *  `current` for the live pseudo-entry; the diff is computed over the
	 *  union of keys, listing every key whose value would change. */
	async rollbackDiff(name: string): Promise<RollbackDiffEntry[]> {
		const [snapshot, current] = await Promise.all([
			get<SnapshotConfigResponse>(`${this.#basePath}/${encodeURIComponent(name)}/config`),
			get<SnapshotConfigResponse>(`${this.#basePath}/current/config`)
		]);
		const keys = new SvelteSet([...Object.keys(snapshot.config), ...Object.keys(current.config)]);
		const entries: RollbackDiffEntry[] = [];
		for (const key of keys) {
			const before = current.config[key] ?? '';
			const after = snapshot.config[key] ?? '';
			if (before !== after) entries.push({ key, before, after });
		}
		return entries.sort((a, b) => a.key.localeCompare(b.key));
	}

	/** Stores the automatic policy. Retain must be below the snapshot limit; the server re-checks it. */
	async saveSchedule(frequency: Exclude<SnapshotFrequency, 'off'>, retain: number): Promise<boolean> {
		return this.#scheduleWrite(async () => {
			this.schedule = await put<VmSnapshotSchedule>(this.#schedulePath, { frequency, retain });
		});
	}

	/** Removes the automatic policy. Snapshots already taken are kept. */
	async clearSchedule(): Promise<boolean> {
		return this.#scheduleWrite(async () => {
			await del(this.#schedulePath);
			this.schedule = null;
		});
	}

	async #scheduleWrite(write: () => Promise<void>): Promise<boolean> {
		this.scheduleSaving = true;
		this.scheduleError = null;
		try {
			await write();
			return true;
		} catch (error: unknown) {
			this.scheduleError = errorMessage(error, () => m['vms.schedule.errorSave']());
			return false;
		} finally {
			this.scheduleSaving = false;
		}
	}

	clearError(): void {
		this.error = null;
	}

	async dispatch(kind: TaskKind, name: string, request: () => Promise<SnapshotTaskResponse>): Promise<boolean> {
		if (this.inFlight) return false;
		this.inFlight = true;
		this.error = null;
		try {
			const task = await request();
			this.#tray.track({ upid: task.upid, kind, vmid: this.vmid, name, cluster: this.cluster });
			return true;
		} catch (error: unknown) {
			this.error = errorMessage(error, () => m['vms.snapshots.errorOperation']());
			return false;
		} finally {
			this.inFlight = false;
		}
	}
}

function errorMessage(error: unknown, fallback: () => string): string {
	return error instanceof ApiRequestError ? error.message : fallback();
}
