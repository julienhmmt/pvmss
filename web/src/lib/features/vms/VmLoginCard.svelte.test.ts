import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import { VmDetailStore, type VmDetailEntity } from './detail.svelte';
import VmLoginCard from './VmLoginCard.svelte';

let storeInstance: VmDetailStore;
const toast = new ToastRegion();

vi.mock('./detail.svelte', async (importOriginal) => {
	const original = await importOriginal<typeof import('./detail.svelte')>();
	return { ...original, getVmDetailContext: () => storeInstance };
});

vi.mock('#lib/shared/ui/toast.svelte.js', async (importOriginal) => {
	const original = await importOriginal<typeof import('#lib/shared/ui/toast.svelte.js')>();
	return { ...original, getToastContext: () => toast };
});

const KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g';
const login = { user: 'root', sshKeys: [KEY], passwordSet: true, loginEditable: true };
const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>();
let component: ReturnType<typeof mount> | undefined;

async function settle(): Promise<void> {
	for (let i = 0; i < 5; i++) {
		await Promise.resolve();
		await tick();
	}
	await new Promise((done) => setTimeout(done, 0));
	flushSync();
}

async function render(body: object, ostype = 'l26'): Promise<void> {
	fetchMock.mockImplementation((_url, init) =>
		Promise.resolve(init?.method === 'PUT' ? new Response(null, { status: 204 }) : Response.json(body))
	);
	storeInstance = new VmDetailStore('default', 101);
	storeInstance.entity = { vmid: 101, name: 'web-01', ostype } as VmDetailEntity;
	component = mount(VmLoginCard, { target: document.body });
	await settle();
}

const byTestId = (id: string): HTMLElement | null => document.querySelector(`[data-testid="${id}"]`);

function type(selector: string, value: string): void {
	const field = document.querySelector<HTMLInputElement | HTMLTextAreaElement>(`dialog ${selector}`);
	if (!field) throw new Error(`no field ${selector}`);
	field.value = value;
	field.dispatchEvent(new Event('input', { bubbles: true }));
	flushSync();
}

async function save(): Promise<unknown> {
	document.querySelector('dialog form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
	await settle();
	const call = fetchMock.mock.calls.find(([, init]) => init?.method === 'PUT');
	return call ? JSON.parse(call[1]?.body as string) : undefined;
}

describe('VmLoginCard', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	beforeEach(() => vi.stubGlobal('fetch', fetchMock));
	afterEach(async () => {
		if (component) await unmount(component);
		component = undefined;
		document.body.innerHTML = '';
		fetchMock.mockReset();
		vi.unstubAllGlobals();
	});

	it('stays hidden when the login cannot be changed', async () => {
		await render({ ...login, loginEditable: false });
		expect(byTestId('vm-login')).toBeNull();
	});

	it('shows the fixed address, and nothing on DHCP', async () => {
		await render({ ...login, ipAddress: '10.0.0.10/24' });
		expect(byTestId('vm-fixed-address')?.textContent).toContain('10.0.0.10/24');
		await unmount(component as ReturnType<typeof mount>);
		await render(login);
		expect(byTestId('vm-fixed-address')).toBeNull();
	});

	it('does not ask for the login of a Windows machine', async () => {
		await render(login, 'win11');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('keeps the current user and password when only the keys change', async () => {
		await render(login);
		byTestId('vm-login-edit')?.click();
		flushSync();
		type('textarea', '');
		expect(await save()).toEqual({ user: 'root' });
	});

	it('refuses an invalid user name without calling the server', async () => {
		await render(login);
		byTestId('vm-login-edit')?.click();
		flushSync();
		type('input', 'Alice');
		expect(await save()).toBeUndefined();
		expect(document.querySelector('dialog')?.textContent).toContain(m['vms.create.login.errorUser']());
	});
});
