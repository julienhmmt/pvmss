import { describe, expect, it, vi } from 'vitest';
import { bulkTargets, runBulk } from './catalog-bulk';
import type { AdminCatalogStore } from './admin-catalog.svelte';

function storeWith(partial: Partial<AdminCatalogStore>): AdminCatalogStore {
	return {
		filteredNodes: [],
		filteredRealStorages: [],
		filteredBridges: [],
		filteredIsos: [],
		filteredTemplates: [],
		toggleNode: vi.fn(() => Promise.resolve()),
		toggleTemplate: vi.fn(() => Promise.resolve()),
		...partial
	} as unknown as AdminCatalogStore;
}

describe('bulkTargets', () => {
	it('skips rows already in the target state and missing rows', () => {
		const store = storeWith({
			filteredNodes: [
				{ name: 'a', enabled: false, vmCount: 0 },
				{ name: 'b', enabled: true, vmCount: 3 },
				{ name: 'c', enabled: false, vmCount: 0, missing: true }
			] as AdminCatalogStore['filteredNodes']
		});
		expect(bulkTargets(store, 'nodes', true)).toHaveLength(1);
		const disable = bulkTargets(store, 'nodes', false);
		expect(disable).toHaveLength(1);
		expect(disable[0]?.vmCount).toBe(3);
	});

	it('never approves a template whose disk is unreadable', () => {
		const toggleTemplate = vi.fn(() => Promise.resolve());
		const store = storeWith({
			filteredTemplates: [
				{ vmid: 1, enabled: false, missing: false, diskUnreadable: true },
				{ vmid: 2, enabled: false, missing: false, diskUnreadable: false }
			] as AdminCatalogStore['filteredTemplates'],
			toggleTemplate
		});
		const targets = bulkTargets(store, 'templates', true);
		expect(targets).toHaveLength(1);
		void targets[0]?.toggle(true);
		expect(toggleTemplate).toHaveBeenCalledWith(2, true);
	});
});

describe('runBulk', () => {
	it('counts failures and keeps going', async () => {
		const ok = vi.fn(() => Promise.resolve());
		const bad = vi.fn(() => Promise.reject(new Error('x')));
		const result = await runBulk(
			[
				{ vmCount: 0, toggle: ok },
				{ vmCount: 0, toggle: bad },
				{ vmCount: 0, toggle: ok }
			],
			true
		);
		expect(result).toEqual({ done: 2, failed: 1 });
		expect(ok).toHaveBeenCalledTimes(2);
	});
});
