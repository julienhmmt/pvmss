import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { mount, tick } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import RealmsPanel from './RealmsPanel.svelte';

const list = {
	migrationPending: true,
	discoveryFailed: false,
	realms: [
		{ name: 'corp', type: 'ad', enabled: true, unavailable: false, locked: false, users: 2, sessions: 3, vms: 4 },
		{ name: 'pve', type: 'pve', enabled: true, unavailable: false, locked: true, users: 0, sessions: 0, vms: 0 }
	]
};

function stubApi() {
	const fetchMock = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response(JSON.stringify(list), { headers: { 'Content-Type': 'application/json' } })));
	vi.stubGlobal('fetch', fetchMock);
	return fetchMock;
}

const writes = (fetchMock: ReturnType<typeof stubApi>) => fetchMock.mock.calls.filter(([, init]) => (init?.method ?? 'GET') !== 'GET');

const button = (root: Element, text: string) => [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text);

describe('RealmsPanel', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		vi.unstubAllGlobals();
		document.body.innerHTML = '';
	});

	it('locks pve and disables only after a confirmation showing the impact', async () => {
		const fetchMock = stubApi();
		mount(RealmsPanel, { target: document.body, props: { cluster: 'east' } });
		await vi.waitFor(() => expect(document.querySelector('[data-testid="realm-corp"]')).not.toBeNull());

		expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/v1/admin/clusters/east/realms');
		expect(document.querySelectorAll('[data-testid="realm-pve"] button')).toHaveLength(0);

		button(document.querySelector('[data-testid="realm-corp"]')!, 'Disable')!.click();
		await tick();
		expect(document.body.textContent).toContain('2 users, 3 active sessions and 4 VMs');

		button(document.body, 'Cancel')!.click();
		await tick();
		expect(writes(fetchMock)).toHaveLength(0);

		button(document.querySelector('[data-testid="realm-corp"]')!, 'Disable')!.click();
		await tick();
		document.querySelector<HTMLButtonElement>('[data-testid="realm-confirm"]')!.click();
		await vi.waitFor(() => expect(writes(fetchMock)).toHaveLength(1));
		expect(writes(fetchMock)[0]?.[0]).toBe('/api/v1/admin/clusters/east/realms/corp');
	});
});
