import { flushSync, mount, unmount } from 'svelte';
import { expect, it, vi } from 'vitest';
import { m } from '#lib/paraglide/messages.js';
import Page from './+page.svelte';

const guide = {
	id: 'intro',
	lang: 'en',
	title: 'Intro',
	category: 'Guides',
	bodyMd: 'First steps',
	audience: 'user',
	enabled: true,
	isSystem: false,
	sortOrder: 0
};

function runAction(action: 'toggle' | 'delete'): void {
	if (action === 'toggle') {
		document.querySelector<HTMLButtonElement>('tbody [role="switch"]')?.click();
		return;
	}
	const label = m['admin.docs.deleteLabel']({ title: guide.title });
	document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)?.click();
	flushSync();
	const input = document.querySelector<HTMLInputElement>('[data-testid="doc-delete-confirm-input"]');
	if (!input) throw new Error('delete dialog did not open');
	input.value = guide.id;
	input.dispatchEvent(new Event('input', { bubbles: true }));
	flushSync();
	document.querySelector<HTMLButtonElement>('[data-testid="doc-delete-confirm"]')?.click();
}

it.each(['toggle', 'delete'] as const)('shows a failed %s once and allows retry without an unhandled rejection', async (action) => {
	const fetchMock = vi.fn()
		.mockResolvedValueOnce(Response.json([guide]))
		.mockResolvedValueOnce(Response.json({ code: 'internal_error' }, { status: 500 }))
		.mockResolvedValueOnce(Response.json({ status: 'ok' }));
	vi.stubGlobal('fetch', fetchMock);
	const page = mount(Page, { target: document.body });
	try {
		const toggle = () => document.querySelector('tbody [role="switch"]');
		await vi.waitFor(() => expect(toggle()).toBeTruthy());
		runAction(action);
		await vi.waitFor(() => expect(document.querySelectorAll('[role="alert"]')).toHaveLength(1));
		expect(toggle()?.getAttribute('aria-checked')).toBe('true');

		runAction(action);
		await vi.waitFor(() => {
			if (action === 'delete') expect(toggle()).toBeNull();
			else expect(toggle()?.getAttribute('aria-checked')).toBe('false');
		});
		expect(document.querySelector('[role="alert"]')).toBeNull();
	} finally {
		await unmount(page);
		vi.unstubAllGlobals();
	}
});
