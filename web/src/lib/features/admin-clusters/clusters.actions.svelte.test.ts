import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiErrorText, sent, stubApiError, stubApiOk } from '../../../test/stub-api';
import { AdminClustersStore, statusHint, statusLabel, statusTone, tlsAnnouncement, type AdminCluster, type ClusterInput} from './clusters.svelte';

const alpha = { name: 'alpha', displayName: 'Alpha' } as AdminCluster;
const input = {} as ClusterInput;
const base = '/api/v1/admin/clusters';

function makeStore(): AdminClustersStore {
	const store = new AdminClustersStore();
	store.clusters = [alpha];
	return store;
}

afterEach(() => vi.unstubAllGlobals());

describe.each([
	['update', (s: AdminClustersStore) => s.update('alpha', input), `PUT ${base}/alpha`],
	['rename', (s: AdminClustersStore) => s.rename('alpha', 'beta'), `PUT ${base}/alpha/rename`],
	['vm creation on', (s: AdminClustersStore) => s.setVMCreation('alpha', true), `PUT ${base}/alpha/vm-creation`],
	['vm creation off', (s: AdminClustersStore) => s.setVMCreation('alpha', false), `PUT ${base}/alpha/vm-creation`],
	['remove', (s: AdminClustersStore) => s.remove('alpha'), `DELETE ${base}/alpha`]
])('AdminClustersStore %s', (_name, run, request) => {
	it('calls its route and announces the change', async () => {
		const fetchMock = stubApiOk(alpha);
		const store = makeStore();
		expect(await run(store)).toBe(true);
		expect(sent(fetchMock)).toEqual([request]);
		expect(store.announce).not.toBeNull();
	});

	it('keeps the list and shows the server message on refusal', async () => {
		stubApiError('refused');
		const store = makeStore();
		expect(await run(store)).toBe(false);
		expect(store.clusters).toEqual([alpha]);
		expect(store.error).toBe(apiErrorText());
	});
});

describe('AdminClustersStore test and refresh', () => {
	it('tests a cluster then reloads the list', async () => {
		const fetchMock = stubApiOk({ status: 'ok' });
		const store = makeStore();
		await store.test('alpha');
		expect(sent(fetchMock)).toEqual([`POST ${base}/alpha/test`, `GET ${base}`]);
		expect(store.announce).not.toBeNull();
	});

	it('reloads only when stale', async () => {
		const fetchMock = stubApiOk([]);
		const store = makeStore();
		await store.refreshIfStale();
		await store.refreshIfStale(60_000);
		expect(fetchMock).toHaveBeenCalledTimes(1);
	});

	it('shows a load failure', async () => {
		stubApiError('down', 500);
		const store = makeStore();
		await store.load();
		expect(store.error).toBe(apiErrorText());
	});
});

describe('cluster status helpers', () => {
	it.each([['ok', 'ok', false], ['unreachable', 'error', true], ['error', 'error', true], [null, 'off', false]] as const)(
		'describes %s',
		(status, tone, hasHint) => {
			expect(statusTone(status)).toBe(tone);
			expect(statusHint(status) !== null).toBe(hasHint);
			expect(statusLabel(status)).not.toBe('');
		}
	);

	it.each(['verified', 'skipped', 'failed'] as const)('announces a %s TLS result', (tlsStatus) => {
		expect(tlsAnnouncement('alpha', { status: 'ok', tlsStatus, testedAt: '' })).toContain('alpha');
	});

	it('stays silent without a TLS result', () => {
		expect(tlsAnnouncement('alpha', null)).toBeNull();
	});
});
