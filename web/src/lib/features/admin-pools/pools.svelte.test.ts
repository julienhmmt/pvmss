import { afterEach, describe, expect, it, vi } from 'vitest';
import { PoolsStore } from './pools.svelte';
import { m } from '#lib/paraglide/messages.js';

const SEARCH_DEBOUNCE_MS = 300;

const clusterOptions = [{ name: 'musclegrid', displayName: 'musclegrid' }];

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

function stubFetch(...responses: Response[]): ReturnType<typeof vi.fn> {
	const fetchMock = vi.fn();
	for (const response of responses) {
		fetchMock.mockResolvedValueOnce(response);
	}
	vi.stubGlobal('fetch', fetchMock);
	return fetchMock;
}

describe('PoolsStore', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('links the exact account without displaying credentials', async () => {
		const fetchMock = stubFetch(jsonResponse(201, { name: 'pvmss-sam-corp', username: 'sam@corp', managed: true }));
		const store = new PoolsStore();
		store.cluster = 'musclegrid';
		await store.create('', '', { username: 'sam@corp', register: true });
		const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
		expect(JSON.parse(init.body as string)).toEqual({ username: 'sam@corp', register: true });
		expect(store.createdCredentials).toBeNull();
		expect(store.pools[0]?.name).toBe('pvmss-sam-corp');
	});

	it('loads pools and applies case-insensitive server search', async () => {
		const pools = [
			{ name: 'alice', comment: '', total: 7, running: 3, stopped: 4, managed: false },
			{ name: 'carol', comment: '', total: 0, running: 0, stopped: 0, managed: true }
		];
		const fetchMock = stubFetch(
			jsonResponse(200, clusterOptions),
			jsonResponse(200, pools),
			jsonResponse(200, [pools[1]])
		);
		const store = new PoolsStore();

		await store.load();
		store.applySearch('CAR');
		await vi.waitFor(() => {
			expect(store.pools).toEqual([pools[1]]);
		}, { timeout: SEARCH_DEBOUNCE_MS + 100 });
		expect(fetchMock).toHaveBeenLastCalledWith(
			'/api/v1/admin/pools?cluster=musclegrid&search=CAR',
			expect.objectContaining({ headers: { Accept: 'application/json' } })
		);
	});

	it('creates and deletes through the API while exposing status', async () => {
		stubFetch(
			jsonResponse(201, { name: 'pvmss-carol', username: 'pvmss-carol', password: 'gen-pw-123', comment: '', managed: true }),
			jsonResponse(200, { status: 'deleted', userDeleted: true })
		);
		const store = new PoolsStore();
		store.cluster = 'musclegrid';

		await store.create('carol', '');
		expect(store.pools).toHaveLength(1);
		expect(store.pools[0]?.managed).toBe(true);
		expect(store.pools[0]?.name).toBe('pvmss-carol');
		expect(store.createdCredentials).not.toBeNull();
		expect(store.createdCredentials?.password).toBe('gen-pw-123');
		await store.remove('pvmss-carol');
		expect(store.pools).toHaveLength(0);
		expect(store.announce).toBe(m['admin.pools.deleted']({ name: 'pvmss-carol' }));
	});

	it('does not warn about intentionally retained SSO accounts', async () => {
		stubFetch(jsonResponse(200, { status: 'deleted', userDeleted: false, userRetained: true }));
		const store = new PoolsStore();
		store.cluster = 'musclegrid';

		await store.remove('pvmss-carol');
		expect(store.userDeleteWarning).toBeNull();
		expect(store.announce).toBe(m['admin.pools.deleted']({ name: 'pvmss-carol' }));
	});

	it('keeps a visible warning when the Proxmox account survives the delete', async () => {
		stubFetch(jsonResponse(200, { status: 'deleted', userDeleted: false }));
		const store = new PoolsStore();
		store.cluster = 'musclegrid';

		await store.remove('pvmss-carol');
		expect(store.userDeleteWarning).toBe(m['admin.pools.deletedUserFailed']({ name: 'pvmss-carol' }));
		store.dismissUserDeleteWarning();
		expect(store.userDeleteWarning).toBeNull();
	});

	it('dismissCredentials clears the createdCredentials state', async () => {
		stubFetch(
			jsonResponse(201, { name: 'pvmss-carol', username: 'pvmss-carol', password: 'gen-pw', comment: '', managed: true })
		);
		const store = new PoolsStore();
		store.cluster = 'musclegrid';
		await store.create('carol', '');
		expect(store.createdCredentials).not.toBeNull();
		store.dismissCredentials();
		expect(store.createdCredentials).toBeNull();
	});
});
