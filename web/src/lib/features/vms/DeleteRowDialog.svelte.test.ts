import { beforeEach, describe, expect, it, vi } from 'vitest';
import { mount, tick } from 'svelte';
import DeleteRowDialog from './DeleteRowDialog.svelte';
import type { VmListItem } from './list.svelte';

const deleteRow = vi.hoisted(() => vi.fn());
vi.mock('./list.svelte', () => ({ getVmListContext: () => ({ deleteRow }) }));
vi.mock('#lib/shared/ui/toast.svelte.js', () => ({ getToastContext: () => ({ success: vi.fn(), error: vi.fn() }) }));

function machine(status: VmListItem['status']): VmListItem {
	return { cluster: 'alpha', clusterDisplayName: 'Alpha', vmid: 100, name: 'web-01', node: 'pve-1', status, pool: 'p', tags: [], ostype: 'l26', cpuCores: 1, memoryTotal: 1024 };
}

const warning = () => document.querySelector('[data-testid="vm-row-delete-running-warning"]');
const confirm = () => document.querySelector<HTMLButtonElement>('[data-testid="vm-row-delete-confirm"]')!;

beforeEach(() => {
	document.body.innerHTML = '';
	deleteRow.mockReset();
});

describe('DeleteRowDialog', () => {
	it('warns before the first click when the machine runs, and forces the stop', async () => {
		deleteRow.mockResolvedValue({ ok: true });
		mount(DeleteRowDialog, { target: document.body, props: { machine: machine('running') } });
		await tick();
		expect(warning()).not.toBeNull();
		confirm().click();
		expect(deleteRow).toHaveBeenCalledWith('alpha', 100, true);
	});

	it('asks again when a machine listed as stopped turns out to run', async () => {
		deleteRow.mockResolvedValue({ ok: false, code: 'vm_running' });
		mount(DeleteRowDialog, { target: document.body, props: { machine: machine('stopped') } });
		await tick();
		expect(warning()).toBeNull();
		confirm().click();
		expect(deleteRow).toHaveBeenCalledWith('alpha', 100, false);
		await vi.waitFor(() => expect(warning()).not.toBeNull());
	});
});
