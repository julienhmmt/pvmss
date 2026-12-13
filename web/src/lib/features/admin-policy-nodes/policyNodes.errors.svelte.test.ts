import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiErrorText, stubApiError, stubApiOk } from '../../../test/stub-api';
import { AdminPolicyNodesStore, parseNodeCapacityExport } from './policyNodes.svelte';

const caps = { maxVms: 1, maxVcpus: 1, maxRamGb: 1, maxDiskGb: 1 };

afterEach(() => {
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe('AdminPolicyNodesStore failures', () => {
	it('rethrows a refused save with its code, then clears it', async () => {
		stubApiError('too low', 409, 'node_limit_below_usage');
		const store = new AdminPolicyNodesStore();
		await expect(store.save('n1', caps)).rejects.toThrow();
		expect(store.saveErrorCode).toBe('node_limit_below_usage');
		store.clearSaveError();
		expect(store.saveError).toBeNull();
	});

	it('reports the nodes of a refused import section as failed', async () => {
		stubApiError('refused');
		const store = new AdminPolicyNodesStore();
		const report = await store.importNodes([{ cluster: 'b', nodes: [{ node: 'n1', ...caps }] }, { cluster: 'c', nodes: [] }], true);
		expect(report).toEqual([{ cluster: 'b', node: 'n1', result: 'failed', error: apiErrorText() }]);
	});

	it('exports every cluster, or nothing when one cannot be read', async () => {
		stubApiOk({ nodes: [{ node: 'n1', ...caps }] });
		const store = new AdminPolicyNodesStore();
		store.clusterOptions = [{ name: 'a' }] as typeof store.clusterOptions;
		expect(await store.exportAllClusterCaps()).toEqual([{ cluster: 'a', nodes: [{ node: 'n1', ...caps }] }]);
		stubApiError('down', 500);
		expect(await store.exportAllClusterCaps()).toBeNull();
		expect(store.saveError).toBe(apiErrorText());
	});

	it('disables refresh until the server allows it again', async () => {
		vi.useFakeTimers();
		stubApiError('slow down', 429, 'refresh_too_soon');
		const store = new AdminPolicyNodesStore();
		await store.refresh();
		expect(store.refreshDisabled).toBe(true);
		await vi.advanceTimersByTimeAsync(5000);
		expect(store.refreshDisabled).toBe(false);
	});

	it('reports other refresh failures without disabling', async () => {
		stubApiError('broken', 500);
		const store = new AdminPolicyNodesStore();
		await store.refresh();
		expect(store.refreshError).toBe(apiErrorText());
		expect(store.refreshDisabled).toBe(false);
		await store.retryConnection();
		expect(store.error).not.toBeNull();
	});

	it.each(['1', '{"kind":"other"}', '{"kind":"pvmss-node-capacity","version":9}', '{"kind":"pvmss-node-capacity","version":2,"clusters":[{}]}'])(
		'rejects the import file %s',
		(text) => expect(() => parseNodeCapacityExport(text)).toThrow()
	);
});
