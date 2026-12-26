import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import CloudImageForm from './CloudImageForm.svelte';
import CloudImagesPage from '../../../routes/admin/cloud-images/+page.svelte';
import { suggestTemplateName, type CloudImageOptions, type TemplateBuild } from './template-builds';

const session = { role: 'admin' };
vi.mock('#lib/features/auth/session.svelte.js', () => ({ getSessionContext: () => session }));

const options: CloudImageOptions = {
	images: [{ node: 'pve1', storage: 'local', file: 'debian-13-genericcloud-amd64.qcow2', sizeBytes: 1024 }],
	importStorages: [{ node: 'pve1', name: 'local' }, { node: 'pve2', name: 'local' }],
	diskStorages: [{ node: 'pve1', name: 'local-lvm' }],
	bridges: [{ node: 'pve1', name: 'vmbr0' }]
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
		return Promise.resolve(Response.json([{ id: 'default', name: 'Default' }]));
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

	async function render(initial: number): Promise<void> {
		onStarted.mockReset();
		component = mount(CloudImageForm, {
			target: document.body,
			props: { cluster: 'default', options: offered, initial, cancelHref: '/admin/cloud-images', onStarted }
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
		await render(-1);
		const url = document.querySelector<HTMLInputElement>('input[type="url"]');
		if (!url) throw new Error('no address field');
		url.value = 'https://cloud.example/noble.img';
		url.dispatchEvent(new Event('input', { bubbles: true }));
		await settle();

		expect(await submit()).toMatchObject({ url: 'https://cloud.example/noble.img', file: '', name: 'noble', node: 'pve1', imageStorage: 'local' });
	});

	it('refuses a node without approved storage or bridge', async () => {
		offered = { ...options, bridges: [] };
		await render(0);
		expect(document.body.textContent).toContain(m['admin.cloudImages.unapproved']({ node: 'pve1' }));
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

	it('explains how to add a storage for images', async () => {
		offered = { images: [], importStorages: [], diskStorages: [], bridges: [] };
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
