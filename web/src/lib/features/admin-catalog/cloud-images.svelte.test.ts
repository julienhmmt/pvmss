import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import { CloudImagesStore } from './cloud-images.svelte';
import CloudImageForm from './CloudImageForm.svelte';
import CloudImagesPage from '../../../routes/admin/cloud-images/+page.svelte';
import { suggestTemplateName, type CloudImageOptions, type TemplateBuild } from './template-builds';

const session = { role: 'admin' };
vi.mock('#lib/features/auth/session.svelte.js', () => ({ getSessionContext: () => session }));

const options: CloudImageOptions = {
	images: [
		{ storage: 'local', shared: false, nodes: ['pve1'], file: 'debian-13-genericcloud-amd64.qcow2', sizeBytes: 1024 },
		{ storage: 'nfs', shared: true, nodes: ['pve0', 'pve1', 'pve2'], file: 'noble.qcow2', sizeBytes: 1024 }
	],
	importStorages: [
		{ name: 'local', shared: false, nodes: ['pve0'] },
		{ name: 'local', shared: false, nodes: ['pve1'] }
	],
	nodes: [
		{ name: 'pve0', online: true, approved: false, diskStorages: ['local-lvm'], bridges: [{ name: 'vmbr0', comment: '' }] },
		{ name: 'pve1', online: true, approved: true, diskStorages: ['local-lvm'], bridges: [{ name: 'vmbr0', comment: 'Office LAN' }] },
		{ name: 'pve2', online: true, approved: true, diskStorages: ['ceph'], bridges: [{ name: 'vmbr1', comment: '' }, { name: 'vmbr2', comment: '' }] },
		{ name: 'pve3', online: false, approved: true, diskStorages: [], bridges: [] }
	]
};
const build: TemplateBuild = { id: 1, node: 'pve1', name: 'debian-13', image: 'a.qcow2', vmid: 0, step: 'import', error: '', startedAt: '2026-12-26T10:00:00Z' };

const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>();
let builds: TemplateBuild[] = [];
let offered = options;
let component: ReturnType<typeof mount> | undefined;

async function settle(): Promise<void> {
	await vi.advanceTimersByTimeAsync(0);
	for (let i = 0; i < 20; i++) {
		await Promise.resolve();
		await tick();
	}
	flushSync();
}

const byTestId = (id: string): HTMLElement | null => document.querySelector(`[data-testid="${id}"]`);

beforeAll(() => setLocale('en', { reload: false }));
beforeEach(() => {
	vi.useFakeTimers();
	document.body.innerHTML = '';
	builds = [];
	offered = options;
	fetchMock.mockReset();
	fetchMock.mockImplementation((url, init) => {
		if (init?.method === 'POST') return Promise.resolve(Response.json(build));
		if (url.includes('cloud-images')) return Promise.resolve(Response.json(offered));
		if (url.includes('template-builds')) return Promise.resolve(Response.json(builds));
		return Promise.resolve(Response.json([{ name: 'default', displayName: 'Default' }]));
	});
	vi.stubGlobal('fetch', fetchMock);
});
afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

describe('suggestTemplateName', () => {
	it.each([
		['debian-13-genericcloud-amd64.qcow2', 'debian-13-genericcloud-amd64'],
		['https://cloud.example/noble/Ubuntu_24.04.img?x=1', 'ubuntu-24-04'],
		['', '']
	])('%s -> %s', (source, name) => expect(suggestTemplateName(source)).toBe(name));
});

describe('CloudImageForm', () => {
	const onStarted = vi.fn();

	async function render(initial = -1, busy = false): Promise<void> {
		onStarted.mockReset();
		component = mount(CloudImageForm, {
			target: document.body,
			props: { cluster: 'default', options: offered, initial: offered.images[initial], busy, cancelHref: '/admin/cloud-images', onStarted }
		});
		await settle();
	}

	async function submit(): Promise<unknown> {
		document.querySelector('form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await settle();
		const write = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST');
		return write ? JSON.parse(write[1]?.body as string) : undefined;
	}

	it('builds from an image already on Proxmox, with the default hardware', async () => {
		await render(0);

		expect(await submit()).toEqual({
			cluster: 'default',
			node: 'pve1',
			name: 'debian-13-genericcloud-amd64',
			imageStorage: 'local',
			file: 'debian-13-genericcloud-amd64.qcow2',
			url: '',
			checksum: '',
			diskStorage: 'local-lvm',
			bridge: 'vmbr0',
			cpuCores: 2,
			memoryMB: 2048,
			diskGB: 10,
			uefi: true
		});
		expect(onStarted).toHaveBeenCalledWith('debian-13');
	});

	it('asks for an address when no image is chosen', async () => {
		await render();
		const url = document.querySelector<HTMLInputElement>('input[type="url"]');
		if (!url) throw new Error('no address field');
		url.value = 'https://cloud.example/noble.img';
		url.dispatchEvent(new Event('input', { bubbles: true }));
		await settle();

		expect(await submit()).toMatchObject({ url: 'https://cloud.example/noble.img', file: '', name: 'noble', node: 'pve1', imageStorage: 'local' });
	});

	function field(label: string): HTMLSelectElement {
		const found = [...document.querySelectorAll('label')].find((item) => item.textContent.includes(label));
		return document.getElementById(found?.htmlFor ?? '') as HTMLSelectElement;
	}

	/** The test DOM has no `:checked` for options, which Svelte reads. */
	async function choose(select: HTMLSelectElement, value: string): Promise<void> {
		select.value = value;
		select.querySelector = () => [...select.options].find((option) => option.value === value) ?? null;
		select.dispatchEvent(new Event('change', { bubbles: true }));
		await settle();
	}

	it('names the bridges with their comment', async () => {
		await render(0);
		expect(field(m['admin.cloudImages.bridge']()).textContent).toContain('vmbr0 - Office LAN');
	});

	it('offers the nodes of a shared image, with the resources of the chosen one', async () => {
		await render(1);
		const node = field(m['admin.cloudImages.node']());
		expect([node.value, [...node.options].map((option) => option.value)]).toEqual(['pve1', ['pve0', 'pve1', 'pve2']]);

		await choose(node, 'pve2');
		expect(await submit()).toMatchObject({ node: 'pve2', imageStorage: 'nfs', diskStorage: 'ceph', bridge: 'vmbr1' });
	});

	it('refuses a node that is not approved', async () => {
		await render(1);
		const node = field(m['admin.cloudImages.node']());
		await choose(node, 'pve0');
		expect(document.body.textContent).toContain(m['admin.cloudImages.unapproved']({ node: 'pve0' }));
		expect((byTestId('cloud-image-start') as HTMLButtonElement).disabled).toBe(true);
	});

	it('waits for the end of a running build', async () => {
		await render(0, true);
		expect((byTestId('cloud-image-start') as HTMLButtonElement).disabled).toBe(true);
	});
});

describe('cloud images page', () => {
	async function render(role = 'admin'): Promise<void> {
		session.role = role;
		component = mount(CloudImagesPage, { target: document.body });
		await settle();
	}

	it('links each image to the form', async () => {
		await render();
		expect(byTestId('cloud-image-add')?.getAttribute('href')).toBe(
			'/admin/cloud-images/new?node=pve1&storage=local&file=debian-13-genericcloud-amd64.qcow2'
		);
	});

	it('searches by name and says when nothing matches', async () => {
		await render();
		const search = byTestId('cloud-image-search') as HTMLInputElement;
		const type = async (value: string): Promise<number> => {
			search.value = value;
			search.dispatchEvent(new Event('input', { bubbles: true }));
			await settle();
			return document.querySelectorAll('[data-testid="cloud-image-row"]').length;
		};
		expect(await type('NOBLE')).toBe(1);
		expect(await type('fedora')).toBe(0);
		expect(document.body.textContent).toContain(m['admin.cloudImages.noMatchTitle']());

		byTestId('cloud-image-reset-filters')?.click();
		await settle();
		expect(document.querySelectorAll('[data-testid="cloud-image-row"]')).toHaveLength(2);
	});

	it('filters by storage and node, a shared image being on each of its nodes', () => {
		const store = new CloudImagesStore();
		store.options = options;
		const files = (): string[] => store.filtered.map((image) => image.file);
		store.nodeFilter = 'pve2';
		expect(files()).toEqual(['noble.qcow2']);
		store.nodeFilter = 'pve1';
		store.sort('file');
		expect(files()).toEqual(['noble.qcow2', 'debian-13-genericcloud-amd64.qcow2']);
		store.storageFilter = 'local';
		expect(files()).toEqual(['debian-13-genericcloud-amd64.qcow2']);
	});

	it('lists a shared image once and names the offline nodes', async () => {
		await render();
		expect(document.querySelectorAll('[data-testid="cloud-image-row"]')).toHaveLength(2);
		expect(document.body.textContent).toContain(m['admin.cloudImages.offline']({ nodes: 'pve3' }));
	});

	it('explains how to add a storage for images', async () => {
		offered = { images: [], importStorages: [], nodes: [] };
		await render();
		expect(document.body.textContent).toContain(m['admin.cloudImages.noStorage']());
		expect(byTestId('cloud-image-download')).toBeNull();
	});

	it('follows a build until it ends, read-only for auditors', async () => {
		builds = [build];
		await render('auditor');
		expect(byTestId('cloud-image-add')).toBeNull();
		expect(byTestId('cloud-image-build')?.textContent).toContain(m['admin.cloudImages.stepImport']());

		builds = [{ ...build, step: 'failed', error: 'no space left' }];
		await vi.advanceTimersByTimeAsync(3000);
		await settle();
		expect(byTestId('cloud-image-build')?.textContent).toContain('no space left');

		fetchMock.mockClear();
		await vi.advanceTimersByTimeAsync(9000);
		expect(fetchMock).not.toHaveBeenCalled();
	});
});
