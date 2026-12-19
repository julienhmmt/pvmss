import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick } from 'svelte';
import AccountsPanelHarness from './AccountsPanelHarness.svelte';
import type { AdminAccountsStore, LocalAccount } from './accounts.svelte.js';
import { setLocale } from '#lib/paraglide/runtime.js';

function account(disabled: boolean): LocalAccount {
	return { id: 1, username: 'bob', role: 'admin', disabled } as LocalAccount;
}

async function mountWith(acc: LocalAccount): Promise<AdminAccountsStore> {
	let store!: AdminAccountsStore;
	mount(AccountsPanelHarness, {
		target: document.body,
		props: { onStore: (s: AdminAccountsStore) => (store = s) }
	});
	store.accounts = [acc];
	store.loading = false;
	flushSync();
	await tick();
	return store;
}

function toggleButton(label: string): HTMLButtonElement {
	const el = document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
	if (!el) throw new Error(`no button ${label}`);
	return el;
}

describe('AccountsPanel enable/disable', () => {
	beforeAll(async () => {
		await setLocale('en', { reload: false });
	});

	afterEach(() => {
		document.body.replaceChildren();
	});

	it('waits for confirmation before changing a role', async () => {
		const store = await mountWith(account(false));
		const spy = vi.spyOn(store, 'setRole').mockResolvedValue(true);
		toggleButton('Change role for bob').click();
		await tick();
		const select = document.querySelector<HTMLSelectElement>('select[name="account-role"]')!;
		select.value = 'operator';
		select.dispatchEvent(new Event('change', { bubbles: true }));
		await tick();
		expect(spy).not.toHaveBeenCalled();
		document.querySelector<HTMLButtonElement>('[data-testid="account-role-save"]')!.click();
		await tick();
		expect(spy).toHaveBeenCalledWith(1, 'operator');
	});
	it('enables a disabled account at once, without a confirm', async () => {
		const store = await mountWith(account(true));
		const spy = vi.spyOn(store, 'setDisabled').mockResolvedValue(true);
		toggleButton('Enable bob').click();
		await tick();
		expect(spy).toHaveBeenCalledWith(1, false);
		expect(document.querySelector('[data-testid="account-toggle-confirm"]')).toBeNull();
	});

	it('asks before disabling, since that ends live sessions', async () => {
		const store = await mountWith(account(false));
		const spy = vi.spyOn(store, 'setDisabled').mockResolvedValue(true);
		toggleButton('Disable bob').click();
		await tick();
		expect(spy).not.toHaveBeenCalled();
		document.querySelector<HTMLButtonElement>('[data-testid="account-toggle-confirm"]')!.click();
		await tick();
		expect(spy).toHaveBeenCalledWith(1, true);
	});
});
