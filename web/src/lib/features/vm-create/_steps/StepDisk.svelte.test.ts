import { describe, it, expect, vi, afterEach } from 'vitest';
import { flushSync, mount } from 'svelte';
import StepDisk from './StepDisk.svelte';
import { VmCreateStore, type VmCreateCatalog } from '../create.svelte';
import { m } from '#lib/paraglide/messages.js';

vi.mock('../create.svelte', async (importOriginal) => {
	const original = await importOriginal<typeof import('../create.svelte')>();
	return { ...original, getVmCreateContext: () => storeInstance };
});

// Assigned before mount in each test; the mock above hands it to StepDisk.
let storeInstance: VmCreateStore;

function catalogWith(template: VmCreateCatalog['templates'][number]): VmCreateCatalog {
	return {
		cluster: 'default',
		nodes: ['pve-node-02'],
		storages: [
			{ name: 'local-lvm', node: 'pve-node-02' },
			{ name: 'ceph-data', node: 'pve-node-02' }
		],
		bridges: [],
		isos: [],
		profiles: [],
		templates: [template],
		tags: []
	};
}

function mountWith(template: VmCreateCatalog['templates'][number], targetStorage: string): VmCreateStore {
	storeInstance = new VmCreateStore();
	storeInstance.catalog = catalogWith(template);
	storeInstance.mode = 'detailed';
	storeInstance.node = 'pve-node-02';
	storeInstance.sourceType = 'template';
	storeInstance.templateId = template.vmid;
	storeInstance.diskStorage = targetStorage;
	mount(StepDisk, { target: document.body });
	return storeInstance;
}

function hint(): string | null {
	return document.querySelector('[data-testid="full-clone-hint"]')?.textContent ?? null;
}

describe('StepDisk full-clone hint (issue 04)', () => {
	it('shows the storage-differs hint for a template on another storage', () => {
		mountWith(
			{ vmid: 9001, node: 'pve-node-02', name: 'alpine', diskSizeGB: 2, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 },
			'ceph-data'
		);
		expect(hint()).not.toBeNull();
		document.body.innerHTML = '';
	});

	it('shows no hint for a template on the same storage', () => {
		mountWith(
			{ vmid: 9001, node: 'pve-node-02', name: 'alpine', diskSizeGB: 2, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 },
			'local-lvm'
		);
		expect(hint()).toBeNull();
		document.body.innerHTML = '';
	});
});

// ISO-source disk layout: bus choice, extra rows, the Windows pin and the
// disk-count cap (multi-disk-create tickets 03/05).
describe('StepDisk multi-disk (ISO source)', () => {
	function isoCatalog(maxDisksPerVM: number): VmCreateCatalog {
		return {
			cluster: 'default',
			nodes: ['pve-node-02'],
			storages: [{ name: 'local-lvm', node: 'pve-node-02' }],
			bridges: [],
			isos: [],
			profiles: [],
			templates: [],
			tags: [],
			gabarit: { maxSockets: 4, maxCores: 8, maxMemoryMB: 16384, maxDiskPerVMGB: 500, maxDisksPerVM, maxNetworkCards: 4, maxSnapshots: 5, isolationVlanTag: 0 },
			busSlots: { virtio: 16, scsi: 31, sata: 6, ide: 2 }
		};
	}

	function mountISO(setup?: (store: VmCreateStore) => void, maxDisksPerVM = 0): VmCreateStore {
		storeInstance = new VmCreateStore();
		storeInstance.catalog = isoCatalog(maxDisksPerVM);
		storeInstance.mode = 'detailed';
		storeInstance.sourceType = 'iso';
		storeInstance.node = 'pve-node-02';
		setup?.(storeInstance);
		mount(StepDisk, { target: document.body });
		return storeInstance;
	}

	function addButton(): HTMLButtonElement | null {
		return [...document.querySelectorAll('button')].find((b) => b.textContent?.includes(m['vms.create.addDisk']())) ?? null;
	}

	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('sends the chosen boot bus in the request', () => {
		const store = mountISO((s) => {
			s.diskBus = 'virtio';
			s.diskStorage = 'local-lvm';
		});
		expect(store.buildRequest().disk?.bus).toBe('virtio');
	});

	it('adds and removes extra disk rows', () => {
		const store = mountISO();
		expect(document.querySelectorAll('[data-testid="extra-disk-row"]')).toHaveLength(0);

		addButton()?.click();
		flushSync();
		expect(document.querySelectorAll('[data-testid="extra-disk-row"]')).toHaveLength(1);

		document.querySelector<HTMLButtonElement>('[data-testid="extra-disk-row"] button')?.click();
		flushSync();
		expect(store.extraDisks).toHaveLength(0);
	});

	it('chooses a free bus when the boot disk fills SCSI and stops when every slot is used', () => {
		const store = mountISO((s) => {
			s.catalog = { ...isoCatalog(0), busSlots: { scsi: 1, virtio: 0, sata: 1, ide: 0 } };
		});
		addButton()?.click();
		flushSync();

		expect(store.buildRequest().disks?.[0]?.bus).toBe('sata');
		expect(addButton()).toBeNull();
	});

	it('stops adding Windows disks when SATA fills even if other buses are free', () => {
		const store = mountISO((s) => {
			s.ostype = 'win11';
			s.catalog = { ...isoCatalog(0), busSlots: { scsi: 31, virtio: 16, sata: 1, ide: 2 } };
		});
		expect(addButton()).toBeNull();
		store.addDisk();
		expect(store.extraDisks).toHaveLength(0);
	});

	it('builds the request with extras after the boot disk', () => {
		const store = mountISO((s) => {
			s.diskStorage = 'local-lvm';
			s.extraDisks = [{ bus: 'sata', storage: 'local-lvm', sizeGB: 10 }];
		});
		const request = store.buildRequest();
		expect(request.disk?.bus).toBe('scsi');
		expect(request.disks).toEqual([{ bus: 'sata', storage: 'local-lvm', sizeGB: 10 }]);
	});

	it('hides the add button at the disk-count cap', () => {
		const store = mountISO(undefined, 2);
		expect(addButton()).not.toBeNull();
		addButton()?.click();
		flushSync();
		expect(store.extraDisks).toHaveLength(1);
		expect(addButton()).toBeNull();
	});

	it('pins every bus to SATA with disabled selects on a Windows ISO', () => {
		const store = mountISO((s) => {
			s.ostype = 'win11';
			s.diskBus = 'virtio';
			s.diskStorage = 'local-lvm';
			s.extraDisks = [{ bus: 'scsi', storage: 'local-lvm', sizeGB: 10 }];
		});
		const selects = [...document.querySelectorAll('select')].filter((el) => el.disabled);
		expect(selects.length).toBeGreaterThanOrEqual(2);
		expect(selects.every((el) => el.value === 'sata')).toBe(true);
		const request = store.buildRequest();
		expect(request.disk?.bus).toBe('sata');
		expect(request.disks?.[0]?.bus).toBe('sata');
	});

});

// Template-source disk layout: inherited facts are read-only, while extras
// count the disks the clone already brings (multi-disk-create ticket 06).
describe('StepDisk multi-disk (template source)', () => {
	function templateCatalog(template: VmCreateCatalog['templates'][number], maxDisksPerVM = 0): VmCreateCatalog {
		return {
			...catalogWith(template),
			gabarit: { maxSockets: 4, maxCores: 8, maxMemoryMB: 16384, maxDiskPerVMGB: 500, maxDisksPerVM, maxNetworkCards: 4, maxSnapshots: 5, isolationVlanTag: 0 },
			busSlots: { virtio: 16, scsi: 31, sata: 6, ide: 2 }
		};
	}

	function mountTemplate(template: VmCreateCatalog['templates'][number], maxDisksPerVM = 0): VmCreateStore {
		storeInstance = new VmCreateStore();
		storeInstance.catalog = templateCatalog(template, maxDisksPerVM);
		storeInstance.mode = 'detailed';
		storeInstance.node = 'pve-node-02';
		storeInstance.sourceType = 'template';
		storeInstance.templateId = template.vmid;
		storeInstance.diskStorage = 'local-lvm';
		mount(StepDisk, { target: document.body });
		return storeInstance;
	}

	function addButton(): HTMLButtonElement | null {
		return [...document.querySelectorAll('button')].find((button) => button.textContent?.includes(m['vms.create.addDisk']())) ?? null;
	}

	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('shows the inherited boot bus, storage, minimum size and count read-only', () => {
		mountTemplate({ vmid: 9001, node: 'pve-node-02', name: 'alpine', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'virtio', diskCount: 3 });

		const boot = document.querySelector('[data-testid="template-boot-disk"]');
		expect(boot).not.toBeNull();
		expect(document.querySelector('[data-testid="template-boot-bus"]')?.textContent).toBe('virtio');
		expect(boot?.textContent).toContain('local-lvm');
		expect(boot?.textContent).toContain('8 Go');
		expect(boot?.textContent).toContain('3');
		expect(boot?.querySelector('input, select')).toBeNull();
	});

	it('sends extras beside a template clone without sending a boot bus', () => {
		const store = mountTemplate({ vmid: 9001, node: 'pve-node-02', name: 'alpine', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'virtio', diskCount: 3 });
		store.extraDisks = [{ bus: 'sata', storage: 'local-lvm', sizeGB: 10 }];

		const request = store.buildRequest();

		expect(request.templateId).toBe(9001);
		expect(request.disk?.bus).toBeUndefined();
		expect(request.disks).toEqual([{ bus: 'sata', storage: 'local-lvm', sizeGB: 10 }]);
	});

	it('counts inherited template disks against the disk-count cap', () => {
		const store = mountTemplate({ vmid: 9001, node: 'pve-node-02', name: 'alpine', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 2 }, 3);
		expect(addButton()).not.toBeNull();

		addButton()?.click();
		flushSync();

		expect(store.extraDisks).toHaveLength(1);
		expect(addButton()).toBeNull();
		expect(document.querySelector('[data-testid="extra-disk-row"]')?.textContent).toContain(m['vms.create.diskLabel']({ index: 3 }));
	});
});
