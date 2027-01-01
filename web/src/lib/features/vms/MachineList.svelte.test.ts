import { describe, it, expect, beforeAll, afterEach, vi } from 'vitest';
import { mount, tick } from 'svelte';
import MachineList from './MachineList.svelte';
import { VmListStore, getVmListContext, type VmListItem, type VmListResult, type VmQuota } from './list.svelte';
import { VmBulkSelection, getVmBulkContext } from './bulk.svelte';
import { setLocale } from '#lib/paraglide/runtime.js';

vi.mock('./list.svelte', async (importOriginal) => {
	const mod = await importOriginal<typeof import('./list.svelte')>();
	return { ...mod, getVmListContext: vi.fn() };
});
vi.mock('./bulk.svelte', async (importOriginal) => {
	const mod = await importOriginal<typeof import('./bulk.svelte')>();
	return { ...mod, getVmBulkContext: vi.fn() };
});
// Rows derive their display status from the tray; an empty one is enough
// here - the ledger and power-action getters already degrade gracefully
// outside the app shell.
const tray: { tasks: { kind: string; name: string; cluster: string; vmid: number; upid: string }[] } = { tasks: [] };
vi.mock('#lib/features/tasks/tasks.svelte.js', () => ({
	getTaskTrayContext: vi.fn(() => tray)
}));

// The first-visit empty state reads the signed-in principal's role.
const session = vi.hoisted(() => ({ isAdmin: false }));
vi.mock('#lib/features/auth/session.svelte.js', () => ({
	getSessionContext: vi.fn(() => session)
}));

const vmItem: VmListItem = {
	cluster: 'default',
	clusterDisplayName: 'Default',
	vmid: 100,
	name: 'web-01',
	node: 'pve-01',
	status: 'running',
	pool: 'pool-alice',
	tags: ['pvmss'],
	ostype: 'l26',
	cpuCores: 2,
	memoryTotal: 4294967296
};

function makeResult(total: number, quota?: VmQuota): VmListResult {
	const result: VmListResult = {
		items: [vmItem],
		total,
		page: 1,
		pageSize: 10,
		availableNodes: ['pve-01']
	};
	if (quota !== undefined) result.quota = quota;
	return result;
}

function makeStore(initialQuery: string, result: VmListResult): VmListStore {
	const store = new VmListStore({ scope: 'mine', initialQuery, navigate: () => {} });
	store.result = result;
	return store;
}

function vmCountText(): string | null {
	return document.querySelector('[data-testid="vm-count"]')?.textContent ?? null;
}

describe('MachineList machine count', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('renders "N of M machines" when the list is filtered and a quota is present', () => {
		vi.mocked(getVmListContext).mockReturnValue(makeStore('?search=web', makeResult(2, { used: 7, allowed: -1 })));
		mount(MachineList, { target: document.body });
		expect(vmCountText()).toBe('2 of 7 machines');
	});

	it('falls back to the plain count when the filtered list has no quota', () => {
		vi.mocked(getVmListContext).mockReturnValue(makeStore('?status=running', makeResult(2)));
		mount(MachineList, { target: document.body });
		expect(vmCountText()).toBe('2 machines');
	});

	it('renders the plain count when the list is unfiltered, even with a quota', () => {
		vi.mocked(getVmListContext).mockReturnValue(makeStore('', makeResult(7, { used: 7, allowed: -1 })));
		mount(MachineList, { target: document.body });
		expect(vmCountText()).toBe('7 machines');
	});
});

describe('MachineList sorting and selection', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('sorts by CPU from the toolbar sort select', async () => {
		const store = makeStore('', makeResult(1));
		const setSort = vi.spyOn(store, 'setSort').mockImplementation(() => {});
		vi.mocked(getVmListContext).mockReturnValue(store);
		mount(MachineList, { target: document.body });

		const sortField = document.querySelector<HTMLSelectElement>('[data-testid="vm-sort-field"]');
		expect(sortField).not.toBeNull();
		sortField!.value = 'cpu';
		sortField!.dispatchEvent(new Event('change', { bubbles: true }));
		await tick();

		expect(setSort).toHaveBeenCalledWith('cpu');
	});

	it('toggles direction by re-selecting the active sort key', async () => {
		const store = makeStore('', makeResult(1));
		const setSort = vi.spyOn(store, 'setSort').mockImplementation(() => {});
		vi.mocked(getVmListContext).mockReturnValue(store);
		mount(MachineList, { target: document.body });

		const sortDir = document.querySelector('[data-testid="vm-sort-dir"]');
		expect(sortDir).not.toBeNull();
		sortDir?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
		await tick();

		expect(setSort).toHaveBeenCalledWith('name');
	});

	it('offers select-all-matching when the result spans pages, and selects them all', async () => {
		const bulk = new VmBulkSelection();
		vi.mocked(getVmBulkContext).mockReturnValue(bulk);
		const store = makeStore('', makeResult(25));
		const fetchAll = vi.spyOn(store, 'fetchAllMatching').mockResolvedValue([vmItem]);
		vi.mocked(getVmListContext).mockReturnValue(store);
		mount(MachineList, { target: document.body });

		const toggle = document.querySelector('[data-testid="vm-select-mode"]');
		expect(toggle).not.toBeNull();
		toggle?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
		await tick();

		const matching = document.querySelector('[data-testid="vm-bulk-select-all-matching"]');
		expect(matching?.textContent).toContain('25');
		matching?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
		await tick();
		await Promise.resolve();

		expect(fetchAll).toHaveBeenCalled();
		expect(bulk.selectedCount).toBe(1);
	});
});

describe('MachineList first visit', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
		tray.tasks = [];
	});

	function emptyOwnedStore(): VmListStore {
		return makeStore('', { items: [], total: 0, page: 1, pageSize: 10, availableNodes: [], emptyReason: 'no_vms_owned' });
	}

	it('invites a first create when nothing is owned and nothing is being created', () => {
		vi.mocked(getVmListContext).mockReturnValue(emptyOwnedStore());
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="vm-empty-owned"]')).not.toBeNull();
	});

	it('keeps the create invite for a non-admin on first visit', () => {
		session.isAdmin = false;
		vi.mocked(getVmListContext).mockReturnValue(emptyOwnedStore());
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="vm-empty-create"]')).not.toBeNull();
	});

	it('drops the create invite for an admin, who is sent to Admin > All machines instead', () => {
		session.isAdmin = true;
		vi.mocked(getVmListContext).mockReturnValue(emptyOwnedStore());
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="vm-empty-owned"]')).not.toBeNull();
		expect(document.querySelector('[data-testid="vm-empty-create"]')).toBeNull();
		session.isAdmin = false;
	});

	it('shows the machine being prepared instead of the first-create invite', () => {
		tray.tasks = [{ kind: 'vm_create', name: 'web-01', cluster: 'default', vmid: 100, upid: 'UPID:x' }];
		vi.mocked(getVmListContext).mockReturnValue(emptyOwnedStore());
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="vm-empty-owned"]')).toBeNull();
		expect(document.querySelector('[data-testid="vm-empty-provisioning"]')?.textContent).toContain('web-01');
	});
});

describe('MachineList leases', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
	});

	const filterValues = (): string[] => [...document.querySelectorAll<HTMLOptionElement>('#vm-status-filter option')].map((option) => option.value);

	it('warns on the row and offers the filter where machines expire', () => {
		const item: VmListItem = { ...vmItem, lease: { expiresAt: '2030-01-10T12:00:00Z', stage: 'soon' } };
		vi.mocked(getVmListContext).mockReturnValue(makeStore('', { ...makeResult(1), items: [item] }));
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="lease-notice"]')?.textContent).toContain('Expires on Jan 10, 2030');
		expect(filterValues()).toContain('expiring');
	});

	it('stays quiet on a cluster without leases', () => {
		vi.mocked(getVmListContext).mockReturnValue(makeStore('', makeResult(1)));
		mount(MachineList, { target: document.body });
		expect(document.querySelector('[data-testid="lease-notice"]')).toBeNull();
		expect(filterValues()).not.toContain('expiring');
	});

	it('reads and writes the filter in the URL, one status filter at a time', () => {
		const store = makeStore('?lease=expiring', makeResult(1));
		expect(store.queryString()).toBe('lease=expiring');
		expect(store.filtered).toBe(true);
		vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
		store.setStatus('running');
		expect(store.queryString()).toBe('status=running');
		store.setExpiring();
		expect(store.queryString()).toBe('lease=expiring');
		vi.unstubAllGlobals();
	});
});
