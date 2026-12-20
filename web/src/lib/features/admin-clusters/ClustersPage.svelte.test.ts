import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { mount, tick } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import * as session from '#lib/features/auth/session.svelte.js';
import ClustersPage from './ClustersPage.svelte';
import { AdminClustersStore, type AdminCluster } from './clusters.svelte';

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

const cluster: AdminCluster = {
	name: 'secondary',
	displayName: 'prod-pve',
	requireTotp: false,
	oidcRealm: '',
	url: 'https://secondary.invalid',
	tlsInsecureSkipVerify: false,
	tokenId: 'pvmss@pve!service',
	tokenSet: true,
	vmCreationEnabled: true,
	removedAt: null,
	lastTestStatus: 'ok',
	lastTestAt: null,
	lastTestMessage: null,
	proxmoxVersion: '8.2.4',
	nodeCount: 2,
	vmCount: 18,
};

// Edit and Remove live in the row overflow menu; open it, then return the item.
async function openRowItem(action: 'edit' | 'remove'): Promise<HTMLButtonElement | null> {
	document.querySelector<HTMLButtonElement>('[data-testid="cluster-more-secondary"]')!.click();
	await tick();
	return document.querySelector<HTMLButtonElement>(`[data-testid="cluster-${action}-secondary"]`);
}

describe('ClustersPage remove confirmation', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
		vi.unstubAllGlobals();
		vi.restoreAllMocks();
	});

	it('keeps cluster details visible without write actions for auditors', () => {
		const viewer = new session.SessionStore();
		vi.spyOn(viewer, 'role', 'get').mockReturnValue('auditor');
		vi.spyOn(session, 'getSessionContext').mockReturnValue(viewer);
		const store = new AdminClustersStore();
		store.clusters = [cluster];
		mount(ClustersPage, { target: document.body, props: { store } });

		expect(document.body.textContent).toContain(cluster.displayName);
		expect(document.querySelector('[data-shortcut="new"]')).toBeNull();
		expect(document.querySelector('[data-testid="cluster-more-secondary"]')).toBeNull();
		expect(document.querySelector('[role="switch"]')?.hasAttribute('disabled')).toBe(true);
	});

	it('asks for confirmation before removing a cluster', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(200, { status: 'ok' })));
		const store = new AdminClustersStore();
		store.clusters = [cluster];
		const removeSpy = vi.spyOn(store, 'remove');
		mount(ClustersPage, { target: document.body, props: { store } });
		await tick();

		const removeButton = await openRowItem('remove');
		expect(removeButton).not.toBeNull();
		removeButton!.click();
		await tick();

		// The confirmation dialog opened; nothing was deleted yet.
		expect(document.querySelector('[data-testid="cluster-remove-confirm"]')).not.toBeNull();
		expect(removeSpy).not.toHaveBeenCalled();

		expect(document.querySelector('[data-testid="cluster-remove-confirm"]')?.hasAttribute('disabled')).toBe(true);
		const typed = document.querySelector<HTMLInputElement>('[data-testid="cluster-remove-confirm-input"]')!;
		typed.value = 'secondary';
		typed.dispatchEvent(new Event('input'));
		await tick();
		const confirm = document.querySelector<HTMLButtonElement>('[data-testid="cluster-remove-confirm"]');
		confirm!.click();
		await tick();
		await tick();

		expect(removeSpy).toHaveBeenCalledWith('secondary');
		expect(store.clusters).toHaveLength(0);
	});

	it('toggles VM creation from the cluster list', async () => {
		const store = new AdminClustersStore();
		store.clusters = [cluster];
		const toggleSpy = vi.spyOn(store, 'setVMCreation').mockResolvedValue(true);
		mount(ClustersPage, { target: document.body, props: { store } });
		await tick();

		const toggle = document.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="Allow VM creation on prod-pve"]');
		expect(toggle?.getAttribute('aria-checked')).toBe('true');
		toggle!.click();

		expect(toggleSpy).toHaveBeenCalledWith('secondary', false);
	});

	it('requires confirmation before enforcing TOTP', async () => {
		const store = new AdminClustersStore();
		store.clusters = [cluster];
		const update = vi.spyOn(store, 'update').mockResolvedValue(true);
		mount(ClustersPage, { target: document.body, props: { store } });
		await tick();
		(await openRowItem('edit'))!.click();
		await tick();
		const form = document.querySelector<HTMLFormElement>('#cluster-form')!;
		const label = [...form.querySelectorAll('label')].find((item) => item.textContent?.includes('Require TOTP'));
		label!.click();
		await tick();
		form.requestSubmit();
		await tick();
		expect(update).not.toHaveBeenCalled();
		document.querySelector<HTMLButtonElement>('[data-testid="cluster-totp-confirm"]')!.click();
		expect(update).toHaveBeenCalledWith('secondary', expect.objectContaining({ requireTotp: true }));
	});

	it('keeps the TOTP setting and SSO realm when saving an edited cluster', async () => {
		const store = new AdminClustersStore();
		store.clusters = [{ ...cluster, oidcRealm: 'zitadel', requireTotp: true }];
		const updateSpy = vi.spyOn(store, 'update').mockResolvedValue(true);
		mount(ClustersPage, { target: document.body, props: { store } });
		await tick();

		(await openRowItem('edit'))!.click();
		await tick();
		document.querySelector<HTMLFormElement>('form')!.requestSubmit();
		await tick();

		expect(updateSpy).toHaveBeenCalledWith('secondary', expect.objectContaining({ oidcRealm: 'zitadel', requireTotp: true }));
	});

	it('closing the dialog leaves the cluster in place', async () => {
		const store = new AdminClustersStore();
		store.clusters = [cluster];
		const removeSpy = vi.spyOn(store, 'remove');
		mount(ClustersPage, { target: document.body, props: { store } });
		await tick();

		(await openRowItem('remove'))!.click();
		await tick();

		const cancel = [...document.querySelectorAll<HTMLButtonElement>('dialog button')].find(
			(button) => button.textContent?.trim() === 'Cancel'
		);
		expect(cancel).toBeDefined();
		cancel!.click();
		await tick();

		expect(document.querySelector('[data-testid="cluster-remove-confirm"]')).toBeNull();
		expect(removeSpy).not.toHaveBeenCalled();
		expect(store.clusters).toHaveLength(1);
	});
});
