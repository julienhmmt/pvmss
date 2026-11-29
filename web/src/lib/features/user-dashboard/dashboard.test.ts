import { describe, it, expect } from 'vitest';
import { countByStatus, groupFleet, pinnedMachines } from './dashboard.svelte.js';
import type { VmListItem } from '#lib/features/vms/list.svelte.js';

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

describe('countByStatus', () => {
	it('counts an empty fleet as zero everywhere', () => {
		expect(countByStatus([])).toEqual({ running: 0, paused: 0, stopped: 0 });
	});

	it('counts each status', () => {
		const items = [vm(100, 'running'), vm(101, 'running'), vm(102, 'paused'), vm(103, 'stopped')];
		expect(countByStatus(items)).toEqual({ running: 2, paused: 1, stopped: 1 });
	});
});

describe('pinnedMachines', () => {
	it('returns nothing when nothing is pinned', () => {
		expect(pinnedMachines([vm(100, 'running')], new Set())).toEqual([]);
	});

	it('keeps only pinned machines that still exist', () => {
		const items = [vm(100, 'running'), vm(101, 'stopped')];
		const pins = new Set(['alpha/100', 'alpha/999']);
		const result = pinnedMachines(items, pins);
		expect(result.map((item) => item.vmid)).toEqual([100]);
	});
});

describe('groupFleet', () => {
	it('groups an empty fleet into two empty lists', () => {
		expect(groupFleet([])).toEqual({ started: [], stopped: [] });
	});

	it('puts running and paused in started, stopped in stopped, keeping order', () => {
		const items = [vm(100, 'stopped'), vm(101, 'running'), vm(102, 'paused'), vm(103, 'stopped'), vm(104, 'running')];
		const groups = groupFleet(items);
		expect(groups.started.map((item) => item.vmid)).toEqual([101, 102, 104]);
		expect(groups.stopped.map((item) => item.vmid)).toEqual([100, 103]);
	});

	it('has no started rows when every machine is off', () => {
		const groups = groupFleet([vm(100, 'stopped'), vm(101, 'stopped')]);
		expect(groups.started).toEqual([]);
		expect(groups.stopped).toHaveLength(2);
	});
});
