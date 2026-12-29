/**
 * User dashboard data: one fetch of the caller's machines (the list
 * endpoint's quota rides along) plus pure derivations for the status
 * breakdown and the pinned-machines row. No server endpoint of its own -
 * the payload is assembled client-side, mirroring the activity page.
 */
import { ApiRequestError, get } from '#lib/shared/api/client.js';
import { m } from '#lib/paraglide/messages.js';
import { pinKey } from '#lib/features/chrome/pinned-vms.js';
import { leaseNeedsAttention } from '#lib/features/vms/lease.js';
import type { VmListItem, VmListResult, VmQuota } from '#lib/features/vms/list.svelte.js';

/** Pool allowances keep fleets small; same cap as the activity page. */
export const DASHBOARD_PAGE_SIZE = 100;

export interface StatusCounts {
	running: number;
	paused: number;
	stopped: number;
}

/** Machines per status, for the fleet-health rows. */
export function countByStatus(items: readonly VmListItem[]): StatusCounts {
	const counts: StatusCounts = { running: 0, paused: 0, stopped: 0 };
	for (const item of items) counts[item.status] += 1;
	return counts;
}

/** The caller's pinned machines that still exist, in name order. */
export function pinnedMachines(items: readonly VmListItem[], pins: ReadonlySet<string>): VmListItem[] {
	return items.filter((item) => pins.has(pinKey(item)));
}

/** The machines whose lease needs attention, the most urgent first. */
export function expiringMachines(items: readonly VmListItem[]): VmListItem[] {
	return items
		.filter((item) => leaseNeedsAttention(item.lease))
		.sort((a, b) => (a.lease?.expiresAt ?? '').localeCompare(b.lease?.expiresAt ?? ''));
}

export interface FleetGroups {
	/** Powered-on machines (running and paused), in the list's name order. */
	started: VmListItem[];
	/** Stopped machines, same order - rendered greyed below the started rows. */
	stopped: VmListItem[];
}

/** The dashboard fleet list: started machines first, stopped appended. Input
 *  is the list endpoint's name-sorted page, so both groups keep name order. */
export function groupFleet(items: readonly VmListItem[]): FleetGroups {
	const started: VmListItem[] = [];
	const stopped: VmListItem[] = [];
	for (const item of items) {
		if (item.status === 'stopped') stopped.push(item);
		else started.push(item);
	}
	return { started, stopped };
}

export class UserDashboardStore {
	items = $state.raw<readonly VmListItem[]>([]);
	total = $state.raw(0);
	quota = $state.raw<VmQuota | undefined>(undefined);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	/** True once a load completed - distinguishes first paint from a refresh. */
	loaded = $state.raw(false);

	async load(): Promise<void> {
		this.loading = true;
		this.error = null;
		try {
			// shortcut: counts are exact up to 100 machines; pool allowances
			// keep real fleets far below that. Upgrade to a server aggregate
			// if unlimited pools ever grow past the cap.
			const result = await get<VmListResult>(`/api/v1/vms?pageSize=${DASHBOARD_PAGE_SIZE}&sortBy=name`);
			this.items = result.items;
			this.total = result.total;
			this.quota = result.quota;
			this.loaded = true;
		} catch (cause) {
			this.error = cause instanceof ApiRequestError ? cause.message : m['vms.list.errorLoading']();
		} finally {
			this.loading = false;
		}
	}

	/** Visible-tab refresh: only once the first load landed. */
	async refreshIfStale(): Promise<void> {
		if (this.loaded) await this.load();
	}
}
