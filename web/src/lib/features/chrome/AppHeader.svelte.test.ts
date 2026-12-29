import { flushSync, mount, unmount } from 'svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import type { Principal } from '#lib/features/auth/login.svelte.js';
import type { SessionStore } from '#lib/features/auth/session.svelte.js';
import type { ChromeState } from './chrome.svelte';
import AppHeaderHarness from './AppHeaderHarness.test.svelte';

vi.mock('#lib/features/quota-requests/quota-requests.js', () => ({
	fetchMyQuotaRequest: () => Promise.resolve(null)
}));

const { fetchCreations } = vi.hoisted(() => ({ fetchCreations: vi.fn() }));
vi.mock('#lib/features/vm-create/creations.js', async (original) => ({
	...(await original<typeof import('#lib/features/vm-create/creations.js')>()),
	fetchCreations
}));
beforeEach(() => fetchCreations.mockResolvedValue([]));

const alice: Principal = {
	username: 'alice@pve', displayName: 'Alice', pool: 'alice', cluster: 'default', clusterDisplayName: 'Lab',
	provider: 'pve', isAdmin: false, isOwner: false
};

it('keeps task notifications across profile refreshes and clears them for a different user', ({ onTestFinished }) => {
	let session!: SessionStore;
	let chrome!: ChromeState;
	const app = mount(AppHeaderHarness, {
		target: document.body,
		props: {
			ready: (user: SessionStore, shell: ChromeState) => {
				session = user;
				chrome = shell;
			}
		}
	});
	onTestFinished(() => unmount(app));
	flushSync();
	session.principal = alice;
	flushSync();
	expect(document.querySelector('[data-testid="user-menu-profile"]')?.textContent).toContain('Alice');
	expect(document.querySelector('[data-testid="user-menu-logout"]')).not.toBeNull();
	const notice = { id: 'task-1', kind: 'success' as const, message: 'VM created', at: '2026-12-01T10:00:00Z' };
	chrome.notifications?.add(notice);

	session.principal = { ...alice, displayName: 'Alice Smith' };
	flushSync();
	expect(chrome.notifications?.items).toEqual([notice]);

	session.principal = { ...alice, username: 'bob@pve', displayName: 'Bob', pool: 'bob' };
	flushSync();
	expect(chrome.notifications?.items).toEqual([]);

	session.principal = null;
	flushSync();
	expect(chrome.notifications).toBeNull();
});

it('shows the signed-in cluster in the header', ({ onTestFinished }) => {
	let session!: SessionStore;
	const app = mount(AppHeaderHarness, {
		target: document.body,
		props: {
			ready: (user: SessionStore) => {
				session = user;
			}
		}
	});
	onTestFinished(() => unmount(app));
	flushSync();
	expect(document.querySelector('[data-testid="header-cluster"]')).toBeNull();
	session.principal = alice;
	flushSync();
	expect(document.querySelector('[data-testid="header-cluster"]')?.textContent).toContain('Lab');
});

it('shows the clones that ended while the page was closed', async ({ onTestFinished }) => {
	const base = { cluster: 'default', vmid: 101, upid: 'UPID:1', kind: 'vm_create', warnings: [], createdAt: '2026-12-27T10:00:00Z' };
	fetchCreations.mockResolvedValue([
		{ ...base, id: 2, name: 'still-running', status: 'running', upid: 'UPID:2' },
		{ ...base, id: 1, name: 'web-01', status: 'done', finishedAt: '2026-12-27T10:02:00Z' }
	]);
	let session!: SessionStore;
	let chrome!: ChromeState;
	const app = mount(AppHeaderHarness, {
		target: document.body,
		props: {
			ready: (user: SessionStore, shell: ChromeState) => {
				session = user;
				chrome = shell;
			}
		}
	});
	onTestFinished(() => unmount(app));
	flushSync();
	session.principal = alice;
	flushSync();
	await vi.waitFor(() => expect(chrome.notifications?.items).toHaveLength(1));
	expect(chrome.notifications?.items[0]).toMatchObject({ id: 'creation-1', kind: 'success' });
	expect(chrome.notifications?.items[0]?.message).toContain('web-01');
});
