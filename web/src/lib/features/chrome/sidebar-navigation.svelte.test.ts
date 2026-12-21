import { beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { ADMIN_NAV_GROUPS, clusterDetail, nodeDetail, poolDetail, publishVmDetailName, vmDetail } from './admin-nav-items.svelte';
import { SidebarNavigationState } from './sidebar-navigation.svelte';

vi.mock('$app/paths', () => ({ resolve: (path: string) => path }));

beforeAll(() => setLocale('en', { reload: false }));

describe('SidebarNavigationState', () => {
	it.each([
		{ pathname: '/admin', href: '/admin', exact: true, expected: true },
		{ pathname: '/admin/pools', href: '/admin', exact: true, expected: false },
		{ pathname: '/admin/policy/nodes', href: '/admin/policy', exact: true, expected: false },
		{ pathname: '/admin/nodes/default/miniquarium', href: '/admin/nodes', exact: false, expected: true },
		{ pathname: '/vms/default/100', href: '/vms', exact: false, expected: true },
		{ pathname: '/nodes', href: '/', exact: false, expected: false }
	])('matches $pathname against $href with exact=$exact', ({ pathname, href, exact, expected }) => {
		const navigation: SidebarNavigationState = new SidebarNavigationState(1);
		expect(navigation.isItemActive({ pathname, href, exact })).toBe(expected);
	});

	it('keeps the Nodes sidebar link active on node detail routes', () => {
		const nodesItem = ADMIN_NAV_GROUPS.flatMap((group) => group.items).find((item) => item.href === '/admin/nodes');
		expect(nodesItem?.exact).toBe(false);
		if (!nodesItem) throw new Error('Nodes navigation item is missing');
		const navigation: SidebarNavigationState = new SidebarNavigationState(ADMIN_NAV_GROUPS.length);
		expect(navigation.isItemActive({
			pathname: '/admin/nodes/default/miniquarium',
			href: nodesItem.href,
			exact: nodesItem.exact ?? true
		})).toBe(true);
	});

	it('keeps the Pools sidebar link active on pool detail routes', () => {
		const poolsItem = ADMIN_NAV_GROUPS.flatMap((group) => group.items).find((item) => item.href === '/admin/pools');
		expect(poolsItem?.exact).toBe(false);
		if (!poolsItem) throw new Error('Pools navigation item is missing');
		const navigation: SidebarNavigationState = new SidebarNavigationState(ADMIN_NAV_GROUPS.length);
		expect(navigation.isItemActive({
			pathname: '/admin/pools/alice',
			href: poolsItem.href,
			exact: poolsItem.exact ?? true
		})).toBe(true);
	});

	it('derives the node detail level from the URL', () => {
		expect(nodeDetail('/admin/nodes/default/pve%201')).toEqual({
			href: '/admin/nodes/default/pve%201',
			label: 'pve 1',
			title: 'pve 1 · default'
		});
		expect(nodeDetail('/admin/nodes')).toBeNull();
		expect(nodeDetail('/admin/nodes/default')).toBeNull();
		expect(nodeDetail('/admin/nodes/default/pve1/extra')).toBeNull();
		expect(nodeDetail('/admin/nodesx/a/b')).toBeNull();
	});

	it('derives the cluster detail level from the URL', () => {
		expect(clusterDetail('/admin/clusters/lab')).toEqual({ href: '/admin/clusters/lab', label: 'lab' });
		expect(clusterDetail('/admin/clusters')).toBeNull();
		expect(clusterDetail('/admin/clusters/lab/x')).toBeNull();
		expect(clusterDetail('/admin/clusters/%E0%A4%A')).toBeNull();
	});

	it('derives the pool detail level from the URL', () => {
		expect(poolDetail('/admin/pools/alice')).toEqual({ href: '/admin/pools/alice', label: 'alice' });
		expect(poolDetail('/admin/pools')).toBeNull();
	});

	it('labels the VM detail level with the published name, falling back to the vmid', () => {
		const path = '/admin/vms/default/100';
		expect(vmDetail(path)?.label).toBe('VM 100');
		const clear = publishVmDetailName(path, 'web-01');
		expect(vmDetail(path)).toEqual({ href: path, label: 'web-01', title: 'web-01 (100) · default' });
		expect(vmDetail('/admin/vms/default/101')?.label).toBe('VM 101');
		clear();
		expect(vmDetail(path)?.label).toBe('VM 100');
		expect(vmDetail('/admin/vms/default')).toBeNull();
	});

	it('lists each admin destination exactly once, with the Dashboard under Operations', () => {
		const hrefs = ADMIN_NAV_GROUPS.flatMap((group) => group.items.map((item) => item.href));
		expect(new Set(hrefs).size).toBe(hrefs.length);
		expect(ADMIN_NAV_GROUPS[0]?.items.map((item) => item.href)).toContain('/admin');
	});

	it('groups admin navigation into Operations, Infrastructure, Catalog, Users and limits and System', () => {
		const headings = ADMIN_NAV_GROUPS.map((group) => group.heading());
		expect(headings).toEqual(['Operations', 'Infrastructure', 'Catalog', 'Users and limits', 'System']);
		const systemItems = (ADMIN_NAV_GROUPS[4]?.items ?? []).map((item) => item.href);
		expect(systemItems).toContain('/admin/docs');
	});

	it('lets the user close and reopen the active group', () => {
		const navigation: SidebarNavigationState = new SidebarNavigationState(1);
		expect(navigation.isGroupOpen({ index: 0, active: true })).toBe(true);
		navigation.toggleGroup({ index: 0, active: true });
		expect(navigation.isGroupOpen({ index: 0, active: true })).toBe(false);
		navigation.toggleGroup({ index: 0, active: true });
		expect(navigation.isGroupOpen({ index: 0, active: true })).toBe(true);
	});

	it('keeps the explicit user choice when active state changes', () => {
		const navigation: SidebarNavigationState = new SidebarNavigationState(1);
		navigation.toggleGroup({ index: 0, active: false });
		expect(navigation.isGroupOpen({ index: 0, active: true })).toBe(true);
		navigation.toggleGroup({ index: 0, active: true });
		expect(navigation.isGroupOpen({ index: 0, active: false })).toBe(false);
	});
});
