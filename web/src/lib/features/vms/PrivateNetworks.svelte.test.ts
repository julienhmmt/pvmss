import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { mount, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import PrivateNetworks from './PrivateNetworks.svelte';

vi.mock('#lib/features/auth/session.svelte.js', () => ({
	getSessionContext: () => ({ role: 'admin', creationBlocked: false })
}));

let component: ReturnType<typeof mount> | undefined;
beforeAll(() => setLocale('en', { reload: false }));
afterEach(async () => {
	if (component) await unmount(component);
	document.body.innerHTML = '';
	vi.unstubAllGlobals();
});

it('requires confirmation of the SDN apply effects before enabling reservations', async () => {
	const fetchMock = vi.fn(() => Promise.resolve(Response.json({ enabled: false })));
	vi.stubGlobal('fetch', fetchMock);
	component = mount(PrivateNetworks, { target: document.body, props: { cluster: 'default' } });
	await vi.waitFor(() => expect(document.querySelector('section button')).toBeTruthy());
	document.querySelector<HTMLButtonElement>('section button')?.click();
	await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('duplicates NAT rules'));
	expect(fetchMock).toHaveBeenCalledTimes(1);
});

it('explains connectivity before a claim and hides other pools', async () => {
	vi.stubGlobal('fetch', () => Promise.resolve(Response.json({ enabled: true, claims: [{ pool: 'other-pool' }] })));
	component = mount(PrivateNetworks, { target: document.body });
	await vi.waitFor(() => expect(document.body.textContent).toContain('Reserve network'));
	expect(document.body.textContent).toContain('No DHCP or internet access');
	expect(document.body.textContent).not.toContain('other-pool');
});

it('defaults to prepared and blocks on-demand until protection is acknowledged', async () => {
	vi.stubGlobal('fetch', () => Promise.resolve(Response.json({ enabled: false })));
	component = mount(PrivateNetworks, { target: document.body, props: { cluster: 'default' } });
	await vi.waitFor(() => expect(document.querySelector('section select')).toBeTruthy());
	const mode = document.querySelector<HTMLSelectElement>('section select');
	if (!mode) throw new Error('Missing provisioning mode');
	expect(mode.value).toBe('prepared');
	mode.value = 'demand';
	mode.dispatchEvent(new Event('change', { bubbles: true }));
	const enable = () => Array.from(document.querySelectorAll<HTMLButtonElement>('section button'))
		.find((button) => button.textContent?.includes('Enable private networks'));
	await vi.waitFor(() => expect(enable()?.disabled).toBe(true));
	document.querySelector<HTMLInputElement>('section input[type=checkbox]')?.click();
	await vi.waitFor(() => expect(enable()?.disabled).toBe(false));
});

it('offers recovery instead of replaying an interrupted operation', async () => {
	const settings = { enabled: true, onDemand: true, pending: true, pendingVNet: 'p1234567' };
	vi.stubGlobal('fetch', () => Promise.resolve(Response.json(settings)));
	component = mount(PrivateNetworks, { target: document.body, props: { cluster: 'default' } });
	await vi.waitFor(() => expect(document.body.textContent).toContain('Check interrupted operation'));
	expect(document.body.textContent).toContain(settings.pendingVNet);
	expect(document.body.textContent).not.toContain('Disable new claims');
});
