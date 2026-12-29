import { beforeEach, describe, expect, it } from 'vitest';
import { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import {
	announceEjectedIso,
	isoEjectedNotification,
	leaseNotification,
	NotificationsState,
	quotaNotification,
	quotaDecisionMessage,
	type AppNotification
} from './notifications.svelte';
import type { VmLease } from '#lib/features/vms/lease.js';
import type { VmListItem } from '#lib/features/vms/list.svelte.js';
import type { QuotaRequest } from '#lib/features/quota-requests/quota-requests.js';

const note = (id: string, at: string): AppNotification => ({
	id,
	kind: 'info',
	message: id,
	at
});

const request = (status: QuotaRequest['status']): QuotaRequest => ({
	id: 7,
	requester: 'alice',
	cluster: 'c',
	pool: 'p',
	currentQuota: 3,
	requestedQuota: 6,
	reason: '',
	status,
	decidedBy: 'admin',
	decidedAt: '2026-11-16T10:00:00Z',
	createdAt: '2026-11-15T10:00:00Z',
	grantedQuota: 5,
	adminComment: ''
});

describe('NotificationsState', () => {
	beforeEach(() => localStorage.clear());

	it('counts items newer than the last look, per user', () => {
		const state = new NotificationsState('alice');
		state.add(note('a', '2026-11-16T09:00:00Z'));
		state.add(note('b', '2026-11-16T11:00:00Z'));
		expect(state.unread).toBe(2);
		state.markSeen('2026-11-16T10:00:00Z');
		expect(state.unread).toBe(1);
		expect(new NotificationsState('alice').unread).toBe(0);
		expect(localStorage.getItem('pvmss-notifications-seen-v1:bob')).toBeNull();
	});

	it('keeps newest first and ignores duplicates', () => {
		const state = new NotificationsState('alice');
		state.add(note('a', '2026-11-16T09:00:00Z'));
		state.add(note('b', '2026-11-16T11:00:00Z'));
		state.add(note('a', '2026-11-16T12:00:00Z'));
		state.add(null);
		expect(state.items.map((i) => i.id)).toEqual(['b', 'a']);
	});
});

describe('quotaNotification', () => {
	it('is null while pending and tags the decision otherwise', () => {
		expect(quotaNotification(null)).toBeNull();
		expect(quotaNotification(request('pending'))).toBeNull();
		expect(quotaNotification(request('approved'))).toMatchObject({
			id: 'quota-7-approved',
			kind: 'success',
			at: '2026-11-16T10:00:00Z'
		});
		expect(quotaNotification(request('denied'))?.kind).toBe('info');
	});
});

describe('quotaDecisionMessage', () => {
	it('shows the granted number, not the requested one, and the comment', () => {
		const decided = { ...request('approved'), requestedQuota: 9, grantedQuota: 3, adminComment: 'one more only' };
		const message = quotaDecisionMessage(decided);
		expect(message).toContain('3');
		expect(message).not.toContain('9');
		expect(message).toContain('one more only');
	});

	it('never prints -1 for an unlimited grant', () => {
		const message = quotaDecisionMessage({ ...request('approved'), grantedQuota: -1 });
		expect(message).not.toContain('-1');
	});
});

describe('isoEjectedNotification', () => {
	it('names the ISO, the VM and the reason', () => {
		const missing = isoEjectedNotification({ file: 'debian.iso', reason: 'missing' }, 'web-01');
		const disabled = isoEjectedNotification({ file: 'debian.iso', reason: 'disabled' }, 'web-01');
		expect(missing.message).toContain('debian.iso');
		expect(missing.message).toContain('web-01');
		expect(disabled.message).toContain('debian.iso');
		expect(disabled.message).not.toBe(missing.message);
		expect(missing.kind).toBe('info');
	});
});

describe('announceEjectedIso', () => {
	beforeEach(() => localStorage.clear());

	it('shows an info toast and adds the notice to the bell', () => {
		const toast = new ToastRegion();
		const bell = new NotificationsState('alice');
		announceEjectedIso({ file: 'debian.iso', reason: 'disabled' }, 'web-01', toast, bell);
		expect(toast.items).toHaveLength(1);
		expect(toast.items[0]?.variant).toBe('info');
		expect(bell.items).toHaveLength(1);
		expect(bell.items[0]?.message).toBe(toast.items[0]?.message);
	});

	it('still toasts when there is no bell (admins)', () => {
		const toast = new ToastRegion();
		announceEjectedIso({ file: 'debian.iso', reason: 'missing' }, 'web-01', toast, null);
		expect(toast.items).toHaveLength(1);
	});
});

describe('leaseNotification', () => {
	beforeEach(() => localStorage.clear());

	const vm = (vmid: number, lease?: VmLease): VmListItem => ({
		cluster: 'c', clusterDisplayName: 'C', vmid, name: `vm-${vmid}`, node: 'n', status: 'running', pool: 'p', tags: [], ostype: 'l26', cpuCores: 1, memoryTotal: 1,
		...(lease && { lease })
	});
	const soon: VmLease = { expiresAt: '2030-01-10T12:00:00Z', stage: 'soon', since: '2030-01-03T12:00:00Z' };
	const lastDay: VmLease = { ...soon, stage: 'last_day', since: '2030-01-09T12:00:00Z' };

	it('ignores machines whose lease is not close', () => {
		expect(leaseNotification(vm(1), '/x')).toBeNull();
		expect(leaseNotification(vm(1, { expiresAt: soon.expiresAt, stage: 'active' }), '/x')).toBeNull();
	});

	it('stays read after a reload and turns unread again at the next stage', () => {
		const first = new NotificationsState('alice');
		first.setLeases([leaseNotification(vm(1, soon), '/x')]);
		expect(first.unread).toBe(1);
		first.markSeen('2030-01-04T08:00:00.000Z');

		const reloaded = new NotificationsState('alice');
		reloaded.setLeases([leaseNotification(vm(1, soon), '/x')]);
		expect(reloaded.unread).toBe(0);
		reloaded.setLeases([leaseNotification(vm(1, lastDay), '/x')]);
		expect(reloaded.items).toHaveLength(1);
		expect(reloaded.unread).toBe(1);
	});

	it('drops the notice of an extended lease and nothing else', () => {
		const state = new NotificationsState('alice');
		state.add(note('quota-1', '2030-01-01T00:00:00Z'));
		state.setLeases([leaseNotification(vm(1, soon), '/x'), leaseNotification(vm(11, soon), '/x')]);
		state.dropLease('c', 1);
		expect(state.items.map((item) => item.id.split(':')[1] ?? item.id)).toEqual(['11', 'quota-1']);
		state.setLeases([]);
		expect(state.items.map((item) => item.id)).toEqual(['quota-1']);
	});
});
