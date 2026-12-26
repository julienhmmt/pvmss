import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import CloudImageCard from './CloudImageCard.svelte';
import { suggestTemplateName, type CloudImageOptions, type TemplateBuild } from './template-builds';

const session = { role: 'admin' };
vi.mock('#lib/features/auth/session.svelte.js', () => ({ getSessionContext: () => session }));

const options: CloudImageOptions = {
	images: [{ node: 'pve1', storage: 'local', file: 'debian-13-genericcloud-amd64.qcow2', sizeBytes: 1024 }],
	importStorages: [{ node: 'pve1', name: 'local' }, { node: 'pve2', name: 'local' }],
	diskStorages: [{ node: 'pve1', name: 'local-lvm' }],
	bridges: [{ node: 'pve1', name: 'vmbr0' }]
};
const build: TemplateBuild = { id: 1, node: 'pve1', name: 'debian-13', image: 'a.qcow2', vmid: 0, step: 'import', error: '', startedAt: '' };

const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>();
const onBuilt = vi.fn();
let builds: TemplateBuild[] = [];
let offered = options;
let component: ReturnType<typeof mount> | undefined;

async function settle(): Promise<void> {
	for (let i = 0; i < 20; i++) {
		await Promise.resolve();
		await tick();
	}
	flushSync();
}

async function render(role = 'admin'): Promise<void> {
	session.role = role;
	component = mount(CloudImageCard, { target: document.body, props: { cluster: 'default', onBuilt } });
	await vi.advanceTimersByTimeAsync(0);
	await settle();
}

const byTestId = (id: string): HTMLElement | null => document.querySelector(`[data-testid="${id}"]`);

async function openDialog(): Promise<void> {
	byTestId('cloud-image-add')?.click();
	await vi.advanceTimersByTimeAsync(0);
	await settle();
}

async function submit(): Promise<unknown> {
	document.querySelector('dialog form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
	await vi.advanceTimersByTimeAsync(0);
	await settle();
	const write = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST');
	return write ? JSON.parse(write[1]?.body as string) : undefined;
}

beforeAll(() => setLocale('en', { reload: false }));
beforeEach(() => {
	vi.useFakeTimers();
	document.body.innerHTML = '';
	builds = [];
	offered = options;
	onBuilt.mockReset();
	fetchMock.mockReset();
	fetchMock.mockImplementation((url, init) =>
		Promise.resolve(Response.json(init?.method === 'POST' ? build : url.includes('cloud-images') ? offered : builds))
	);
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

describe('CloudImageCard', () => {
	it('builds from an image already on Proxmox', async () => {
		await render();
		await openDialog();

		expect(await submit()).toEqual({
			cluster: 'default',
			node: 'pve1',
			name: 'debian-13-genericcloud-amd64',
			imageStorage: 'local',
			file: 'debian-13-genericcloud-amd64.qcow2',
			url: '',
			checksum: '',
			diskStorage: 'local-lvm',
			bridge: 'vmbr0'
		});
		expect(byTestId('cloud-image-build')?.textContent).toContain(m['admin.cloudImages.stepImport']());
	});

	it('asks for an address when Proxmox has no image', async () => {
		offered = { ...options, images: [] };
		await render();
		await openDialog();
		const url = document.querySelector<HTMLInputElement>('dialog input[type="url"]');
		if (!url) throw new Error('no address field');
		url.value = 'https://cloud.example/noble.img';
		url.dispatchEvent(new Event('input', { bubbles: true }));
		await settle();

		expect(await submit()).toMatchObject({ url: 'https://cloud.example/noble.img', file: '', name: 'noble', node: 'pve1', imageStorage: 'local' });
	});

	it('explains how to add a storage for images', async () => {
		offered = { images: [], importStorages: [], diskStorages: [], bridges: [] };
		await render();
		await openDialog();

		expect(document.querySelector('dialog')?.textContent).toContain(m['admin.cloudImages.noStorage']());
		expect(document.querySelector('dialog form')).toBeNull();
	});

	it('follows a build and reloads the templates once it ends', async () => {
		builds = [build];
		await render('auditor');
		expect(byTestId('cloud-image-add')).toBeNull();

		builds = [{ ...build, step: 'failed', error: 'no space left' }];
		await vi.advanceTimersByTimeAsync(3000);
		await settle();

		expect(byTestId('cloud-image-build')?.textContent).toContain('no space left');
		expect(onBuilt).toHaveBeenCalledOnce();
	});
});
