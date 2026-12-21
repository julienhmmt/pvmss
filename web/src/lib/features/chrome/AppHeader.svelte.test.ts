import { flushSync, mount, unmount } from 'svelte';
import { expect, it, vi } from 'vitest';
import type { Principal } from '#lib/features/auth/login.svelte.js';
import type { SessionStore } from '#lib/features/auth/session.svelte.js';
import type { ChromeState } from './chrome.svelte';
import AppHeaderHarness from './AppHeaderHarness.test.svelte';

vi.mock('#lib/features/quota-requests/quota-requests.js', () => ({
	fetchMyQuotaRequest: () => Promise.resolve(null)
}));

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
