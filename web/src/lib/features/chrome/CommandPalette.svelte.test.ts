import { expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { goto } from '$app/navigation';
import { setLocale } from '#lib/paraglide/runtime.js';
import CommandPalette from './CommandPalette.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('./chrome.svelte', () => ({ getChromeContext: () => ({ paletteOpen: true, closePalette: vi.fn() }) }));
vi.mock('#lib/features/auth/session.svelte.js', () => ({ getSessionContext: () => ({ isAdmin: true }) }));
vi.mock('#lib/features/chrome/locale.svelte.js', () => ({ getLocaleContext: () => ({ current: 'en' }), docLocale: () => 'en' }));
vi.mock('#lib/shared/api/client.js', () => ({ get: (url: string) => Promise.resolve(url.endsWith('/docs') ? [] : { items: [] }) }));

it('moves to the next visible page before admin prefix matches and opens it on Enter', async () => {
	await setLocale('en', { reload: false });
	const app = mount(CommandPalette, { target: document.body });
	try {
		const input = document.querySelector<HTMLInputElement>('[role="combobox"]')!;
		input.value = 's';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const options = document.querySelectorAll<HTMLElement>('[role="option"]');
		expect(options[0]?.textContent).toContain('Search');
		expect(options[1]?.textContent).toContain('Dashboard');
		expect(document.querySelector('#palette-group-admin')).not.toBeNull();
		for (const option of options) option.scrollIntoView = vi.fn();

		input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
		flushSync();
		expect(options[1]?.getAttribute('aria-selected')).toBe('true');
		expect(input.getAttribute('aria-activedescendant')).toBe(options[1]?.id);

		input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
		expect(goto).toHaveBeenCalledWith('/admin');
	} finally {
		await unmount(app);
	}
});
