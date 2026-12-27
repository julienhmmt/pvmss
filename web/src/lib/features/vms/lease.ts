import { put } from '#lib/shared/api/client.js';
import { formatDate, formatDateTime } from '#lib/shared/format-date.js';
import { m } from '#lib/paraglide/messages.js';

/** Where a VM stands between its creation and its deletion, from the server. */
export type LeaseStage = 'active' | 'soon' | 'last_day' | 'expired' | 'grace';

/** A VM's lease (times in RFC3339 UTC). Absent when the VM does not expire. */
export interface VmLease {
	expiresAt: string;
	stage: LeaseStage;
	/** When the stage began. Absent for `active`. */
	since?: string;
	/** When the VM is deleted. Only in the `grace` stage. */
	deletesAt?: string;
}

/** Days asked for by every "Extend" button; the server caps them at the lease length. */
export const LEASE_EXTENSION_DAYS = 30;

const DAY_MS = 86_400_000;

/** Whether the owner should be warned about this lease. */
export function leaseNeedsAttention(lease: VmLease | undefined): lease is VmLease {
	return lease !== undefined && lease.stage !== 'active';
}

/** The next date that matters: with its time once it is close. */
export function leaseDate(lease: VmLease): string {
	switch (lease.stage) {
		case 'grace':
			return formatDateTime(lease.deletesAt ?? lease.expiresAt);
		case 'last_day':
			return formatDateTime(lease.expiresAt);
		default:
			return formatDate(lease.expiresAt);
	}
}

/** One line for a row: what happened or will happen, and when. */
export function leaseLabel(lease: VmLease): string {
	const date = leaseDate(lease);
	switch (lease.stage) {
		case 'grace':
			return m['vms.lease.deletedAfter']({ date });
		case 'expired':
			return m['vms.lease.expired']({ date });
		default:
			return m['vms.lease.expiresOn']({ date });
	}
}

/** The full explanation on the machine's own page. */
export function leaseBanner(lease: VmLease): string {
	const date = leaseDate(lease);
	switch (lease.stage) {
		case 'grace':
			return m['vms.lease.bannerGrace']({ date, stopped: formatDate(lease.since ?? lease.expiresAt) });
		case 'expired':
			return m['vms.lease.bannerExpired']({ date });
		default:
			return m['vms.lease.bannerSoon']({ date });
	}
}

/** What a machine created now would get, or null when the cluster has no leases. */
export function newLeaseHint(leaseDays: number | undefined, graceDays: number | undefined, now: number = Date.now()): string | null {
	if (!leaseDays) return null;
	const date = formatDate(new Date(now + leaseDays * DAY_MS));
	return graceDays ? m['vms.lease.newHint']({ date, days: graceDays }) : m['vms.lease.newHintNoGrace']({ date });
}

/** Extends a lease and returns the new one. */
export async function extendVmLease(cluster: string, vmid: number): Promise<VmLease> {
	const result = await put<{ lease: VmLease }>(`/api/v1/vms/${encodeURIComponent(cluster)}/${vmid}/lease`, { days: LEASE_EXTENSION_DAYS });
	return result.lease;
}
