import { describe, it, expect, vi, afterEach } from 'vitest';
import { flushSync, mount } from 'svelte';
import StepHardware from './StepHardware.svelte';
import { VmCreateStore, type VmCreateCatalog } from '../create.svelte';
import { m } from '#lib/paraglide/messages.js';

vi.mock('../create.svelte', async (importOriginal) => {
	const original = await importOriginal<typeof import('../create.svelte')>();
	return { ...original, getVmCreateContext: () => storeInstance };
});

// Assigned before mount in each test; the mock above hands it to StepHardware.
let storeInstance: VmCreateStore;

const catalog: VmCreateCatalog = {
	cluster: 'default',
	nodes: ['pve-node-02'],
	storages: [{ name: 'ceph-data', node: 'pve-node-02' }],
	bridges: [{ name: 'vmbr2', node: 'pve-node-02' }],
	isos: [],
	profiles: [],
	templates: [],
	tags: []
};

function mountDetailed(): VmCreateStore {
	storeInstance = new VmCreateStore();
	storeInstance.catalog = catalog;
	storeInstance.mode = 'detailed';
	storeInstance.node = 'pve-node-02';
	mount(StepHardware, { target: document.body });
	return storeInstance;
}

function checkboxByLabel(label: string): HTMLInputElement | null {
	return (
		[...document.querySelectorAll('label')].find((el) => el.textContent?.includes(label))
			?.querySelector('input[type="checkbox"]') ?? null
	);
}

afterEach(() => {
	document.body.innerHTML = '';
});

describe('StepHardware', () => {
	it('toggles startAfterCreate in detailed mode and the request carries it', () => {
		const store = mountDetailed();
		expect(store.startAfterCreate).toBe(true);

		const input = checkboxByLabel(m['vms.create.startAfterCreate']());
		expect(input).not.toBeNull();

		input?.click();
		flushSync();
		expect(store.startAfterCreate).toBe(false);
		expect(store.buildRequest().startAfterCreate).toBe(false);
	});
});
