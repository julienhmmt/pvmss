import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import IpRangesCard from './IpRangesCard.svelte';

const toast = new ToastRegion();
const session = { role: 'admin' };

vi.mock('#lib/shared/ui/toast.svelte.js', async (importOriginal) => {
	const original = await importOriginal<typeof import('#lib/shared/ui/toast.svelte.js')>();
	return { ...original, getToastContext: () => toast };
});
vi.mock('#lib/features/auth/session.svelte.js', () => ({ getSessionContext: () => session }));

const range = { bridge: 'vmbr0', vlan: 20, firstIp: '10.0.0.10', lastIp: '10.0.0.19', prefix: 24, gateway: '10.0.0.1', dns: '', total: 10, used: 3 };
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

async function render(role: string, bridges = ['vmbr1', 'vmbr0', 'vmbr0']): Promise<void> {
	session.role = role;
	component = mount(IpRangesCard, { target: document.body, props: { cluster: 'default', bridges } });
	await settle();
}

const byTestId = (id: string): HTMLElement | null => document.querySelector(`[data-testid="${id}"]`);

async function submit(): Promise<void> {
	document.querySelector('dialog form')?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
	await settle();
}

const writes = () => fetchMock.mock.calls.filter(([, init]) => init?.method === 'PUT');

beforeAll(() => setLocale('en', { reload: false }));
beforeEach(() => {
	document.body.innerHTML = '';
	fetchMock.mockReset();
	fetchMock.mockImplementation((_url, init) => Promise.resolve(Response.json(init?.method === 'PUT' ? range : [range])));
	vi.stubGlobal('fetch', fetchMock);
});
afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.unstubAllGlobals();
});

describe('IpRangesCard', () => {
	it('offers OVS and VNet names for new ranges', async () => {
		await render('admin', ['ovs0', 'labnet']);
		byTestId('ip-range-add')?.click();
		await settle();
		expect([...document.querySelectorAll('dialog option')].map((o) => o.textContent)).toEqual(expect.arrayContaining(['labnet', 'ovs0']));
	});

	it('shows each network with its usage, read-only for an auditor', async () => {
		await render('auditor');

		expect(byTestId('ip-range-row')?.textContent).toContain('vmbr0 (VLAN 20)');
		expect(byTestId('ip-range-row')?.textContent).toContain('3 / 10');
		expect(document.querySelectorAll('[data-testid="ip-ranges"] button')).toHaveLength(0);
	});

	it('edits a range on its own network', async () => {
		await render('admin');
		document.querySelector<HTMLButtonElement>('[data-testid="ip-range-row"] button')?.click();
		await settle();
		await submit();

		expect(writes()).toHaveLength(1);
		expect(writes()[0]?.[0]).toBe('/api/v1/admin/ip-ranges/default/vmbr0/20');
		expect(JSON.parse(writes()[0]?.[1]?.body as string)).toEqual({
			firstIp: '10.0.0.10',
			lastIp: '10.0.0.19',
			prefix: 24,
			gateway: '10.0.0.1',
			dns: ''
		});
	});

	it('does not overwrite an existing range when adding one', async () => {
		await render('admin');
		byTestId('ip-range-add')?.click();
		await settle();
		const vlan = document.querySelector<HTMLInputElement>('dialog input[type="number"]');
		if (!vlan) throw new Error('no VLAN field');
		vlan.value = '20';
		vlan.dispatchEvent(new Event('input', { bubbles: true }));
		await submit();

		expect(writes()).toHaveLength(0);
		expect(document.querySelector('dialog')?.textContent).toContain(m['admin.ipRanges.errorExists']());
	});
});
