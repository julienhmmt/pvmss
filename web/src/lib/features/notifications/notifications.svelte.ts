import { m } from '#lib/paraglide/messages.js';
import type { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import type { EjectedIso } from '#lib/features/vms/detail.svelte.js';
import type { VmListItem } from '#lib/features/vms/list.svelte.js';
import { leaseDate, leaseNeedsAttention, type VmLease } from '#lib/features/vms/lease.js';
import type { QuotaRequest } from '#lib/features/quota-requests/quota-requests.js';

export interface AppNotification {
	id: string;
	kind: 'success' | 'warning' | 'error' | 'info';
	message: string;
	/** ISO timestamp; unread when later than the user's last look. */
	at: string;
	href?: string;
}

const MAX_ITEMS = 20;
const SEEN_KEY_PREFIX = 'pvmss-notifications-seen-v1:';

/** What the admin decided, with their comment when they left one. */
export function quotaDecisionMessage(request: QuotaRequest): string {
	let outcome: string = m['vms.create.quotaRequest.denied']();
	if (request.status === 'approved') {
		outcome = request.grantedQuota === -1
			? m['vms.create.quotaRequest.approvedUnlimited']()
			: m['vms.create.quotaRequest.approved']({ quota: request.grantedQuota });
	}
	return request.adminComment
		? `${outcome} ${m['vms.create.quotaRequest.comment']({ comment: request.adminComment })}`
		: outcome;
}

/** A decided quota request as a notification; null while pending. */
export function quotaNotification(
	request: QuotaRequest | null
): AppNotification | null {
	if (request === null || request.status === 'pending') return null;
	const approved = request.status === 'approved';
	return {
		id: `quota-${request.id}-${request.status}`,
		kind: approved ? 'success' : 'info',
		message: quotaDecisionMessage(request),
		at: request.decidedAt || request.createdAt
	};
}

const LEASE_ID_PREFIX = 'lease-';

function leaseIdPrefix(cluster: string, vmid: number): string {
	return `${LEASE_ID_PREFIX}${cluster}:${vmid}:`;
}

function leaseMessage(lease: VmLease, name: string): string {
	const params = { name, date: leaseDate(lease) };
	if (lease.stage === 'grace') return m['notifications.leaseGrace'](params);
	if (lease.stage === 'expired') return m['notifications.leaseExpired'](params);
	return m['notifications.leaseSoon'](params);
}

/** A lease that needs attention as a notification; null otherwise. Each stage
 *  is its own notice, dated at its start, so it turns the bell unread once. */
export function leaseNotification(vm: VmListItem, href: string): AppNotification | null {
	if (!leaseNeedsAttention(vm.lease)) return null;
	return {
		id: `${leaseIdPrefix(vm.cluster, vm.vmid)}${vm.lease.expiresAt}:${vm.lease.stage}`,
		kind: vm.lease.stage === 'grace' ? 'error' : 'info',
		message: leaseMessage(vm.lease, vm.name),
		// Same format as the last-look time it is compared with.
		// eslint-disable-next-line svelte/prefer-svelte-reactivity -- a one-off timestamp, never mutated
		at: new Date(vm.lease.since ?? vm.lease.expiresAt).toISOString(),
		href
	};
}

/** The notice for an ISO the server ejected before starting `vm`. */
export function isoEjectedNotification(ejected: EjectedIso, vm: string): AppNotification {
	const params = { iso: ejected.file, vm };
	return {
		id: `iso-ejected-${vm}-${ejected.file}-${Date.now()}`,
		kind: 'info',
		message: ejected.reason === 'missing'
			? m['toast.isoEjectedMissing'](params)
			: m['toast.isoEjectedDisabled'](params),
		// eslint-disable-next-line svelte/prefer-svelte-reactivity -- a one-off timestamp, never mutated
		at: new Date().toISOString()
	};
}

/** Shows the ejected-ISO notice as a toast and, for pool users, in the bell. */
export function announceEjectedIso(
	ejected: EjectedIso,
	vm: string,
	toast: ToastRegion,
	bell: NotificationsState | null
): void {
	const notice = isoEjectedNotification(ejected, vm);
	toast.push({ variant: 'info', message: notice.message });
	bell?.add(notice);
}

/**
* The header bell's feed for a pool user: quota decisions, leases and clone
* outcomes (from the server, so they survive reloads) and other task outcomes
* seen this session.
* shortcut: other task outcomes are session-only; a server-side feed would be needed to see ones that ended while signed out.
*/
export class NotificationsState {
	items = $state.raw<readonly AppNotification[]>([]);
	#seenAt = $state('');
	readonly #user: string;

	constructor(user: string) {
		this.#user = user;
		try {
			this.#seenAt = localStorage.getItem(SEEN_KEY_PREFIX + user) ?? '';
		} catch {
			this.#seenAt = '';
		}
	}

	get unread(): number {
		return this.items.filter((item) => item.at > this.#seenAt).length;
	}

	add(item: AppNotification | null): void {
		if (item === null || this.items.some((existing) => existing.id === item.id))
			return;
		this.items = [item, ...this.items]
			.sort((a, b) => b.at.localeCompare(a.at))
			.slice(0, MAX_ITEMS);
	}

	/** Replaces every lease notice with the server's current ones. */
	setLeases(notices: readonly (AppNotification | null)[]): void {
		this.#drop(LEASE_ID_PREFIX);
		for (const notice of notices) this.add(notice);
	}

	/** Removes the notices of a machine whose lease was just extended. */
	dropLease(cluster: string, vmid: number): void {
		this.#drop(leaseIdPrefix(cluster, vmid));
	}

	#drop(idPrefix: string): void {
		this.items = this.items.filter((item) => !item.id.startsWith(idPrefix));
	}

	// eslint-disable-next-line svelte/prefer-svelte-reactivity -- a one-off timestamp, never mutated
	markSeen(now: string = new Date().toISOString()): void {
		this.#seenAt = now;
		try {
			localStorage.setItem(SEEN_KEY_PREFIX + this.#user, now);
		} catch {
			// Blocked storage: the badge clears for this page view only.
		}
	}
}
