import { beforeEach, describe, expect, it, vi } from 'vitest';
import { mount } from 'svelte';
import UserDashboardPage from './UserDashboardPage.svelte';
import { UserDashboardStore } from './dashboard.svelte.js';
import type { VmListItem } from '#lib/features/vms/list.svelte.js';

vi.mock('$app/paths', () => ({
	resolve: (path: string, params?: Record<string, string>) =>
		Object.entries(params ?? {}).reduce((resolved, [key, value]) => resolved.replace(`[${key}]`, encodeURIComponent(value)), path)
}));
vi.mock('#lib/features/auth/session.svelte.js', () => ({
	getSessionContext: () => ({ principal: { username: 'alice', displayName: 'Alice' }, isAdmin: false })
}));

function vm(vmid: number, status: VmListItem['status'], name = `vm-${vmid}`): VmListItem {
	return {
		cluster: 'alpha',
		clusterDisplayName: 'Alpha',
		vmid,
		name,
		node: 'pve-1',
		status,
		pool: 'pool-a',
		tags: [],
		ostype: 'l26',
		cpuCores: 2,
		memoryTotal: 1024
	};
}

function storeWith(items: VmListItem[]): UserDashboardStore {
	const store = new UserDashboardStore();
	store.items = items;
	store.total = items.length;
	store.loaded = true;
	return store;
}

beforeEach(() => {
	document.body.innerHTML = '';
});

describe('UserDashboardPage fleet list', () => {
	it('lists started machines first, stopped greyed below', () => {
		const store = storeWith([vm(100, 'stopped', 'off-one'), vm(101, 'running', 'on-one'), vm(102, 'stopped', 'off-two')]);
		mount(UserDashboardPage, { target: document.body, props: { store } });

		const ordered = [...document.querySelectorAll('ul[data-testid="dashboard-fleet-list"] li')];
		expect(ordered).toHaveLength(3);
		expect(ordered[0]!.textContent).toContain('on-one');
		expect(ordered[1]!.textContent).toContain('off-one');
		expect(ordered[2]!.textContent).toContain('off-two');
		expect(document.querySelectorAll('[data-testid="dashboard-fleet-vm-on"]')).toHaveLength(1);
		expect(document.querySelectorAll('[data-testid="dashboard-fleet-vm-off"]')).toHaveLength(2);
		
		// Greyed through the text color, never row opacity: that drops below AA.
		const offRow = document.querySelector('[data-testid="dashboard-fleet-vm-off"]');
		expect(offRow?.className).not.toContain('opacity');
		expect(offRow?.querySelector('.text-muted-foreground.font-medium')?.textContent).toBe('off-one');
	});

	it('says all machines are off when none are started', () => {
		const store = storeWith([vm(100, 'stopped'), vm(101, 'stopped')]);
		mount(UserDashboardPage, { target: document.body, props: { store } });

		expect(document.querySelector('[data-testid="dashboard-fleet-all-off"]')).not.toBeNull();
	});

	it('does not say all machines are off when one is running', () => {
		const store = storeWith([vm(100, 'stopped'), vm(101, 'running')]);
		mount(UserDashboardPage, { target: document.body, props: { store } });

		expect(document.querySelector('[data-testid="dashboard-fleet-all-off"]')).toBeNull();
	});

	it('badges paused machines inside the started group', () => {
		const store = storeWith([vm(100, 'paused', 'frozen-one')]);
		mount(UserDashboardPage, { target: document.body, props: { store } });

		const row = document.querySelector('[data-testid="dashboard-fleet-vm-on"]');
		expect(row?.textContent).toContain('frozen-one');
		expect(row?.textContent).toMatch(/paused|en pause/i);
		expect(document.querySelector('[data-testid="dashboard-fleet-vm-off"]')).toBeNull();
	});

	it('renders no fleet list when the user owns nothing', () => {
		const store = storeWith([]);
		store.total = 0;
		mount(UserDashboardPage, { target: document.body, props: { store } });

		expect(document.querySelector('[data-testid="dashboard-fleet-list"]')).toBeNull();
	});
});
