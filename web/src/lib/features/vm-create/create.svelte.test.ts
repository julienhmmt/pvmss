import { afterEach, describe, it, expect, vi } from 'vitest';
import { ApiRequestError } from '#lib/shared/api/client.js';
import { VmCreateStore, type VmCreateCatalog, type CreateMode } from './create.svelte';
import { m } from '#lib/paraglide/messages.js';


describe('VmCreateStore.submit with a template disk minimum (issue 04)', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('blocks the request when the disk is below the template minimum', async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		const store = new VmCreateStore();
		store.mode = 'detailed';
		store.name = 'web-01';
		store.templateMinDiskGB = 32;
		store.diskSizeGB = 16;

		const result = await store.submit();

		expect(result).toBeNull();
		expect(fetchMock).not.toHaveBeenCalled();
		expect(store.submitError).not.toBeNull();
	});

	it.each([true, false])('preserves the requested start status after an accepted creation: %s', async (startAfterCreate) => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ upid: 'task' }), {
			status: 202, headers: { 'Content-Type': 'application/json' }
		})));
		const store: VmCreateStore = new VmCreateStore();
		store.startAfterCreate = startAfterCreate;
		expect((await store.submit())?.expectedStatus).toBe(startAfterCreate ? 'running' : 'stopped');
	});

	it('forces the expected status to stopped when the accepted creation carries warnings', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ upid: 'task', warnings: ['extra disk 2 could not be added; the VM was left stopped'] }), {
			status: 202, headers: { 'Content-Type': 'application/json' }
		})));
		const store: VmCreateStore = new VmCreateStore();
		store.startAfterCreate = true;

		expect((await store.submit())?.expectedStatus).toBe('stopped');
	});

	it('still expects a running VM when the warning does not say it was left stopped', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ upid: 'task', warnings: ['the disk could not be resized'] }), {
			status: 202, headers: { 'Content-Type': 'application/json' }
		})));
		const store: VmCreateStore = new VmCreateStore();
		store.startAfterCreate = true;

		expect((await store.submit())?.expectedStatus).toBe('running');
	});

	it('sends the request when the disk meets the template minimum', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn().mockResolvedValue(new Response(JSON.stringify({ task: 't-1' }), { status: 202, headers: { 'Content-Type': 'application/json' } }))
		);
		const store = new VmCreateStore();
		store.mode = 'detailed';
		store.name = 'web-01';
		store.templateMinDiskGB = 32;
		store.diskSizeGB = 32;

		const result = await store.submit();

		expect(result).not.toBeNull();
		expect(store.submitError).toBeNull();
	});
});

describe('VmCreateStore.buildRequest in simple mode', () => {
	function catalog(): VmCreateCatalog {
		return {
			cluster: 'default',
			nodes: ['pve-node-01'],
			storages: [{ name: 'local-lvm', node: 'pve-node-01' }],
			bridges: [],
			isos: [
				{ storage: 'local', node: 'pve-node-01', file: 'debian-12.iso' },
				{ storage: 'local', node: 'pve-node-02', file: 'ubuntu-24.04.iso' }
			],
			profiles: [
				{ id: 'small', label: 'Small', sockets: 1, cpuCores: 1, memoryMB: 2048, diskGB: 20, bus: 'scsi' }
			],
			templates: [
				{ vmid: 9000, node: 'pve-node-02', name: 'debian-12-cloud', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 }
			],
			tags: []
		};
	}

	it('builds a profile request with adjusted placement', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.profileId = 'small';
		store.nodeAdjusted = true;
		store.node = 'pve-node-01';
		store.storageAdjusted = true;
		store.storage = 'local-lvm';

		expect(store.buildRequest()).toEqual({
			cluster: 'default',
			name: 'web-04',
			ostype: 'l26',
			profileId: 'small',
			node: 'pve-node-01',
			disk: { storage: 'local-lvm' },
			startAfterCreate: true,
			uefi: true
		});
	});

	it('never sends a secureBoot field - the EFI disk always gets an empty key store', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.profileId = 'small';

		const request = store.buildRequest();

		expect(request).not.toHaveProperty('secureBoot');
		expect(request.uefi).toBe(true);
	});

	it('builds a profile request with an ISO (auto node - server places on an ISO-holding node)', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.profileId = 'small';
		store.isoFile = 'ubuntu-24.04.iso';

		expect(store.buildRequest()).toEqual({
			cluster: 'default',
			name: 'web-04',
			ostype: 'l26',
			profileId: 'small',
			iso: { storage: 'local', file: 'ubuntu-24.04.iso' },
			startAfterCreate: true,
			uefi: true
		});
	});

	it('builds a profile request with an ISO on the adjusted node', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.profileId = 'small';
		store.isoFile = 'debian-12.iso';
		store.nodeAdjusted = true;
		store.node = 'pve-node-01';

		expect(store.buildRequest()).toEqual({
			cluster: 'default',
			name: 'web-04',
			ostype: 'l26',
			profileId: 'small',
			node: 'pve-node-01',
			iso: { storage: 'local', file: 'debian-12.iso' },
			startAfterCreate: true,
			uefi: true
		});
	});

	it('omits the ISO when the adjusted node does not hold it', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.profileId = 'small';
		store.isoFile = 'ubuntu-24.04.iso';
		store.nodeAdjusted = true;
		store.node = 'pve-node-01';

		expect(store.buildRequest()).toEqual({
			cluster: 'default',
			name: 'web-04',
			ostype: 'l26',
			profileId: 'small',
			node: 'pve-node-01',
			startAfterCreate: true,
			uefi: true
		});
	});

	it('builds a template clone request without placement or disk', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-04';
		store.simpleSource = 'template';
		store.templateId = 9000;
		store.nodeAdjusted = true;
		store.storageAdjusted = true;

		expect(store.buildRequest()).toEqual({
			cluster: 'default',
			name: 'web-04',
			templateId: 9000,
			startAfterCreate: true
		});
	});
});

describe('VmCreateStore.submit error translation', () => {
	afterEach(() => vi.unstubAllGlobals());

	/** Stubs fetch to reject with the given ApiRequestError and submits. */
	async function submitWithError(err: ApiRequestError, mode: CreateMode = 'detailed'): Promise<string | null> {
		vi.stubGlobal('fetch', vi.fn().mockRejectedValue(err));
		const store = new VmCreateStore();
		store.mode = mode;
		store.name = 'web-04';
		store.simpleSource = 'template';
		store.templateId = 9000;
		store.catalog = {
			cluster: 'musclegrid',
			nodes: ['pve-node-01'],
			storages: [{ name: 'local-lvm', node: 'pve-node-01' }],
			bridges: [],
			isos: [],
			profiles: [],
			templates: [{ vmid: 9000, node: 'pve-node-01', name: 'tmpl', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 }],
			tags: []
		};
		await store.submit();
		return store.submitError;
	}

	it('turns placement failures into one plain sentence in simple mode', async () => {
		for (const err of [
			new ApiRequestError(400, 'capacity_exceeded', 'node "miniquarium" disk capacity (48) would be exceeded'),
			new ApiRequestError(400, 'not_approved', 'not approved for this cluster: storage "local-lvm" on node "pve-node-01"')
		]) {
			const msg = await submitWithError(err, 'simple');
			expect(msg).toBe(m['vms.create.errorPlacementSimple']());
		}
	});

	it('keeps name errors specific in simple mode', async () => {
		const msg = await submitWithError(new ApiRequestError(409, 'name_taken', 'taken'), 'simple');
		expect(msg).toBe(m['vms.create.errorNameTaken']());
	});

	it('parses capacity_exceeded into a localized message naming the node and dimension', async () => {
		const err = new ApiRequestError(400, 'capacity_exceeded', 'node "miniquarium" disk capacity (48) would be exceeded');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		expect(msg).toContain('miniquarium');
		// The dimension label is localized (en: "disk", fr: "disque"); assert
		// the numeric capacity and that the raw English word was replaced.
		expect(msg).toContain('48');
		expect(msg).not.toContain('would be exceeded');
	});

	it('parses quota_exceeded into a localized message with used/allowed counts', async () => {
		const err = new ApiRequestError(400, 'quota_exceeded', 'pool "team-a" already holds 5 of 5 allowed VMs');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		expect(msg).toContain('5');
	});

	it('parses gabarit_exceeded (diskGB) into a localized message', async () => {
		const err = new ApiRequestError(400, 'gabarit_exceeded', 'disk size (64 GB) exceeds the configured gabarit (32 GB)');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		expect(msg).toContain('64');
		expect(msg).toContain('32');
	});

	it('parses out_of_range into a localized message with min/max', async () => {
		const err = new ApiRequestError(400, 'out_of_range', 'cpuCores must be between 1 and 32');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		expect(msg).toContain('1');
		expect(msg).toContain('32');
	});

	it('falls back to a fixed message for invalid_request', async () => {
		const err = new ApiRequestError(400, 'invalid_request', 'tpm requires uefi');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		// The fixed invalid_request message does not echo the raw server text.
		expect(msg).not.toContain('tpm requires uefi');
	});

	it('falls back to the generic creation message for an unknown code', async () => {
		const err = new ApiRequestError(500, 'unknown_code', 'something else');
		const msg = await submitWithError(err);
		expect(msg).not.toBeNull();
		// Generic message - does not echo the raw server text.
		expect(msg).not.toContain('something else');
	});
});

describe('VmCreateStore OS type selector', () => {
	function catalog(): VmCreateCatalog {
		return {
			cluster: 'default',
			nodes: ['pve-node-01'],
			storages: [{ name: 'local-lvm', node: 'pve-node-01' }],
			bridges: [],
			isos: [{ storage: 'local', node: 'pve-node-01', file: 'win11.iso' }],
			profiles: [{ id: 'small', label: 'Small', sockets: 1, cpuCores: 1, memoryMB: 2048, diskGB: 20, bus: 'scsi' }],
			templates: [{ vmid: 9000, node: 'pve-node-01', name: 'debian-12-cloud', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 }],
			tags: []
		};
	}

	it('sends ostype on an ISO request and omits it for a template clone', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-05';
		store.profileId = 'small';
		store.isoFile = 'win11.iso';
		store.setOSType('win10');

		expect(store.buildRequest().ostype).toBe('win10');

		store.simpleSource = 'template';
		store.templateId = 9000;

		expect(store.buildRequest()).not.toHaveProperty('ostype');
	});

	it('defaults the payload to l26 when no OS is picked', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.name = 'web-05';
		store.profileId = 'small';

		expect(store.buildRequest().ostype).toBe('l26');
	});

	it('simple mode always uses uefi and sends tpm for win11, whatever detailed mode left behind', () => {
		const store = new VmCreateStore();
		store.mode = 'simple';
		store.simpleSource = 'profile';
		store.setOSType('win11');
		expect(store.buildRequest().tpm).toBe(true);
		store.uefi = false;
		store.tpm = false;
		expect(store.buildRequest()).toMatchObject({ uefi: true, tpm: true });
		store.setOSType('l26');
		expect(store.buildRequest().tpm).toBeUndefined();
	});

	it('selecting win11 turns on uefi and tpm, and the detailed payload carries tpm', () => {
		const store = new VmCreateStore();
		store.catalog = catalog();
		store.mode = 'detailed';
		store.name = 'win-01';
		store.node = 'pve-node-01';
		store.uefi = false;
		store.tpm = false;

		store.setOSType('win11');

		expect(store.uefi).toBe(true);
		expect(store.tpm).toBe(true);

		const request = store.buildRequest();
		expect(request.ostype).toBe('win11');
		expect(request.uefi).toBe(true);
		expect(request.tpm).toBe(true);
	});

	it('windows switches virtio NICs to e1000 and back, keeping other models', () => {
		const store = new VmCreateStore();
		store.nics = [{ bridge: 'a', model: 'virtio' }, { bridge: 'b', model: 'rtl8139' }];
		store.setOSType('win10');
		expect(store.nics.map((nic) => nic.model)).toEqual(['e1000', 'rtl8139']);
		store.setOSType('win11');
		expect(store.nics.map((nic) => nic.model)).toEqual(['e1000', 'rtl8139']);
		store.setOSType('l26');
		expect(store.nics.map((nic) => nic.model)).toEqual(['virtio', 'rtl8139']);
	});

	it('going back from win11 leaves the firmware checkboxes as they are', () => {
		const store = new VmCreateStore();
		store.setOSType('win11');
		store.tpm = false;

		store.setOSType('l26');

		expect(store.ostype).toBe('l26');
		expect(store.uefi).toBe(true);
		expect(store.tpm).toBe(false);
	});
});

describe('VmCreateStore cluster switch (stale responses)', () => {
	afterEach(() => vi.unstubAllGlobals());

	function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
		let resolve: (value: T) => void = () => {};
		const promise = new Promise<T>((done) => {
			resolve = done;
		});
		return { promise, resolve };
	}

	function json(status: number, body: unknown): Response {
		return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
	}

	function catalogFor(cluster: string): VmCreateCatalog {
		return {
			cluster,
			nodes: ['pve-node-01'],
			storages: [{ name: 'local-lvm', node: 'pve-node-01' }],
			bridges: [],
			isos: [],
			profiles: [],
			templates: [],
			tags: []
		};
	}

	const flush = () => new Promise((done) => setTimeout(done, 0));

	it('keeps the selected cluster when the previous cluster answers last', async () => {
		const slowCatalogA = deferred<Response>();
		const slowMachinesA = deferred<Response>();
		vi.stubGlobal(
			'fetch',
			vi.fn((url: string) => {
				if (url.startsWith('/api/v1/vm-create/catalog?cluster=A')) return slowCatalogA.promise;
				if (url.includes('cluster=A')) return slowMachinesA.promise;
				if (url.startsWith('/api/v1/vm-create/catalog?cluster=B')) return Promise.resolve(json(200, catalogFor('B')));
				return Promise.resolve(json(200, { items: [{ vmid: 2, name: 'b-vm', cluster: 'B' }] }));
			})
		);
		const store = new VmCreateStore();

		store.setCluster('A');
		store.setCluster('B');
		await flush();
		slowCatalogA.resolve(json(200, catalogFor('A')));
		slowMachinesA.resolve(json(200, { items: [{ vmid: 1, name: 'a-vm', cluster: 'A' }] }));
		await flush();

		expect(store.catalog?.cluster).toBe('B');
		expect(store.existingMachines).toEqual([{ vmid: 2, name: 'b-vm' }]);
		expect(store.buildRequest().cluster).toBe('B');
	});

	it('does not send the previous cluster when the newly selected one fails', async () => {
		const slowCatalogA = deferred<Response>();
		vi.stubGlobal(
			'fetch',
			vi.fn((url: string) => {
				if (url.startsWith('/api/v1/vm-create/catalog?cluster=A')) return slowCatalogA.promise;
				if (url.startsWith('/api/v1/vm-create/catalog?cluster=B')) return Promise.resolve(json(500, { error: 'boom' }));
				return Promise.resolve(json(200, { items: [] }));
			})
		);
		const store = new VmCreateStore();

		store.setCluster('A');
		store.setCluster('B');
		await flush();
		slowCatalogA.resolve(json(200, catalogFor('A')));
		await flush();

		expect(store.catalog).toBeNull();
		expect(store.buildRequest().cluster).toBe('B');
	});
});

describe('VmCreateStore.loadClusters', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('hides clusters where the admin closed VM creation', async () => {
		const clusters = [
			{ name: 'open', displayName: 'Open', vmCreationEnabled: true },
			{ name: 'closed', displayName: 'Closed', vmCreationEnabled: false }
		];
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(clusters), { status: 200, headers: { 'Content-Type': 'application/json' } })));
		const store = new VmCreateStore();

		await store.loadClusters({ isAdmin: true, cluster: '' });

		expect(store.clusterOptions.map((option) => option.name)).toEqual(['open']);
		expect(store.cluster).toBe('open');
	});
});

describe('VmCreateStore.creationClosed', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('is set when every reachable cluster is closed, and not when none exist', async () => {
		const respond = (body: unknown) => vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }));

		vi.stubGlobal('fetch', respond([{ name: 'a', displayName: 'A', vmCreationEnabled: false }]));
		const closed = new VmCreateStore();
		await closed.loadClusters({ isAdmin: false, cluster: 'a' });
		expect(closed.creationClosed).toBe(true);

		vi.stubGlobal('fetch', respond([]));
		const empty = new VmCreateStore();
		await empty.loadClusters({ isAdmin: false, cluster: '' });
		expect(empty.creationClosed).toBe(false);
	});
});
