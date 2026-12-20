import { describe, expect, it, vi } from 'vitest';
import { SessionStore } from './session.svelte';

const principal = {
	username: 'alice@pve',
	displayName: 'alice',
	pool: 'pool-alice',
	isAdmin: false,
	cluster: 'default',
	clusterDisplayName: 'Default',
	provider: 'pve' as const,
	isOwner: false
};

describe('SessionStore.expire', () => {
	it('drops a known principal once and reports it', () => {
		const session = new SessionStore();
		session.principal = principal;

		expect(session.expire()).toBe(true);
		expect(session.principal).toBeNull();
		// A burst of 401s after the first: nothing left to expire.
		expect(session.expire()).toBe(false);
	});

	it('ignores a 401 for an anonymous visitor', () => {
		expect(new SessionStore().expire()).toBe(false);
	});

	it('exposes admin and owner flags from the principal', () => {
		const session = new SessionStore();
		expect(session.isAdmin).toBe(false);
		expect(session.isOwner).toBe(false);

		session.principal = { ...principal, isAdmin: true, provider: 'bootstrap', isOwner: true };
		expect(session.isAdmin).toBe(true);
		expect(session.isOwner).toBe(true);
	});
});

it('retains the last principal through a connection failure until the server confirms sign-out', async () => {
	const session = new SessionStore();
	session.principal = principal;
	vi.stubGlobal('fetch', vi.fn()
		.mockRejectedValueOnce(new TypeError('network unavailable'))
		.mockResolvedValueOnce(Response.json({ code: 'unauthenticated' }, { status: 401 })));
	try {
		await session.load();
		expect(session.principal).toEqual(principal);
		expect(session.error).toBeTruthy();
		expect(session.loading).toBe(false);

		await session.load();
		expect(session.principal).toBeNull();
		expect(session.error).toBeNull();
	} finally {
		vi.unstubAllGlobals();
	}
});

it('blocks creation without granting an administrator session', () => {
	const session = new SessionStore();
	session.principal = principal;
	expect(session.creationBlocked).toBe(false);
	session.principal = { ...principal, creationBlocked: true };
	expect(session.creationBlocked).toBe(true);
	expect(session.isAdmin).toBe(false);
	session.principal = { ...principal, isAdmin: true };
	expect(session.creationBlocked).toBe(true);
});
