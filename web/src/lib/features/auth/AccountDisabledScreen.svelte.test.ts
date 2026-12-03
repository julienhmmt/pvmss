import { describe, it, expect } from 'vitest';
import { mount } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import AccountDisabledScreen from './AccountDisabledScreen.svelte';

describe('AccountDisabledScreen', () => {
	it('tells the user the account is off and links back to sign in', () => {
		mount(AccountDisabledScreen, { target: document.body });
		expect(document.querySelector('[role="alert"]')?.textContent).toContain(m['accountDisabled.title']());
		expect(document.querySelector('button')?.textContent).toContain(m['accountDisabled.backToLogin']());
		document.body.innerHTML = '';
	});
});
