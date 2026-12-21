import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import type { NodeCapacity } from './policyNodes.svelte';
import PolicyNodesPage from './PolicyNodesPage.svelte';

vi.mock('$app/paths', () => ({
	resolve: (path: string, params?: Record<string, string>) =>
		Object.entries(params ?? {}).reduce((resolved, [key, value]) => resolved.replace(`[${key}]`, encodeURIComponent(value)), path)
}));

const node: NodeCapacity = {
	node: 'pve-node-01',
	status: 'online',
	maxVms: 4,
	maxVcpus: 8,
	maxRamGb: 16,
	maxDiskGb: 100,
	usedVms: 1,
	usedVcpus: 2,
	usedRamGb: 4,
	usedDiskGb: 10,
	physicalVcpus: 16,
	physicalRamGb: 64,
	nodeCpuUsage: 0.1,
	nodeMemoryUsedGb: 12,
	nodeStorageUsedGb: 20,
	nodeStorageTotalGb: 500,
	totalVms: 3,
	approved: true
};

function render() {
	const component = mount(PolicyNodesPage, {
		target: document.body,
		props: {
			nodes: [node],
			loading: false,
			error: null,
			errorCode: null,
			saving: false,
			saveError: null,
			saveErrorCode: null,
			clusterOptions: [{ name: 'default', displayName: 'default' }],
			cluster: 'default',
			onClusterChange: vi.fn(),
			onLoad: vi.fn(),
			onRetry: vi.fn(),
			onSave: vi.fn().mockResolvedValue(undefined),
			refreshedAt: null,
			refreshing: false,
			refreshDisabled: false,
			refreshError: null,
			onRefresh: vi.fn(),
			sortBy: 'node',
			sortDir: 'asc',
			onSort: vi.fn(),
			onImport: vi.fn().mockResolvedValue(null),
			onExportAll: vi.fn().mockResolvedValue(null)
		}
	});
	return component;
}

beforeAll(() => setLocale('en', { reload: false }));

beforeEach(() => {
	document.body.innerHTML = '';
});

describe('PolicyNodesPage node rows', () => {
	it('makes the whole node row open the node details, with the policy origin', async () => {
		const component = render();
		await tick();
		const row = document.querySelector<HTMLTableRowElement>('tbody tr');
		expect(row?.className).toContain('relative');
		const link = document.querySelector<HTMLAnchorElement>('[data-testid="node-details-link"]');
		expect(link?.getAttribute('href')).toBe('/admin/nodes/default/pve-node-01?from=policy');
		expect(link?.className).toContain('after:absolute');
		expect(link?.className).toContain('after:inset-0');
		await unmount(component);
	});

	it('keeps the row actions above the stretched link so they work without navigating', async () => {
		const component = render();
		await tick();
		const actionsCell = document.querySelector<HTMLTableCellElement>('td[data-label="Actions"]');
		expect(actionsCell?.className).toContain('relative');
		expect(actionsCell?.className).toContain('z-10');
		const edit = document.querySelector<HTMLButtonElement>('button[aria-expanded]');
		expect(edit).not.toBeNull();
		edit!.click();
		await tick();
		expect(edit!.getAttribute('aria-expanded')).toBe('true');
		await unmount(component);
	});
});
