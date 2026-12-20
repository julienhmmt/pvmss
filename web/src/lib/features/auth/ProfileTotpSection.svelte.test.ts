import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { mount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import ProfileTotpSection from './ProfileTotpSection.svelte';
import { SessionStore } from './session.svelte';

let sessionStore: SessionStore;

vi.mock('./session.svelte', async (importOriginal) => {
	const original = await importOriginal<typeof import('./session.svelte')>();
	return { ...original, getSessionContext: () => sessionStore };
});

vi.mock('#lib/shared/ui/toast.svelte.js', async (importOriginal) => {
	const original = await importOriginal<typeof import('#lib/shared/ui/toast.svelte.js')>();
	return { ...original, getToastContext: () => new original.ToastRegion() };
});

describe('ProfileTotpSection', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
		vi.unstubAllGlobals();
	});

	it.each([
		[true, false],
		[false, true]
	])('with TOTP enabled=%s offers the setup: %s', async (enabled, offered) => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ enabled }), { status: 200 })));
		sessionStore = new SessionStore();
		sessionStore.principal = {
			username: 'alice@pve',
			displayName: 'alice',
			pool: 'pvmss-alice',
			isAdmin: false,
			cluster: 'default',
			clusterDisplayName: 'Default',
			provider: 'pve',
			isOwner: false
		};
		mount(ProfileTotpSection, { target: document.body });

		await vi.waitFor(() => expect(document.body.textContent).toMatch(/TOTP is set up|Add a code/));
		expect(document.querySelector('[data-testid="profile-totp-start"]') !== null).toBe(offered);
	});
});
