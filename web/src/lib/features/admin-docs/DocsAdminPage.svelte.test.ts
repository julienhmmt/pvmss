import { expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import { goto } from '$app/navigation';
import Page from '../../../routes/admin/docs/+page.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

it.each([
	{ code: 'internal_error', status: 500 },
	{ code: 'invalid_csrf_token', status: 403 }
])('keeps draft content and shows $code in the editor until the user retries', async ({ code, status }) => {
	const fetchMock = vi.fn()
		.mockResolvedValueOnce(Response.json([]))
		.mockResolvedValueOnce(Response.json({ code }, { status }))
		.mockResolvedValueOnce(Response.json({
			id: 'intro', lang: 'en', title: 'Intro', category: 'Guides', bodyMd: 'Draft text',
			audience: 'user', enabled: true, isSystem: false, sortOrder: 0
		}));
	vi.stubGlobal('fetch', fetchMock);
	const page = mount(Page, { target: document.body });
	try {
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('[data-shortcut="new"]')).toBeTruthy());
		document.querySelector<HTMLButtonElement>('[data-shortcut="new"]')?.click();
		flushSync();
		const form = document.querySelector('dialog form');
		const draft = form?.querySelector('textarea');
		if (!form || !draft) throw new Error('editor did not open');
		expect(form.textContent).not.toContain(m['docs.slug']());
		for (const field of form.querySelectorAll<HTMLInputElement>('input[required]')) {
			field.value = field === form.querySelector('input') ? 'Intro' : 'Guides';
			field.dispatchEvent(new Event('input', { bubbles: true }));
		}
		draft.value = 'Draft text';
		draft.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		const save = form.querySelector<HTMLButtonElement>('button[type="submit"]');
		if (!save || save.disabled) throw new Error('cannot submit draft');
		save.click();
		await vi.waitFor(() => expect(document.querySelector('[role="alert"]')).toBeTruthy());
		expect(document.querySelector('dialog [role="alert"]')?.textContent).toBeTruthy();
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(draft.value).toBe('Draft text');
		save.click();
		await vi.waitFor(() => expect(document.querySelector('dialog form')).toBeNull());
		expect(document.querySelector('[role="alert"]')).toBeNull();
	} finally {
		await unmount(page);
		vi.unstubAllGlobals();
	}
});

it('shows only the server-assigned slug and keeps it read-only', async () => {
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json([{
		id: 'original', lang: 'en', title: 'Renamed', category: 'Guides', bodyMd: 'Article',
		audience: 'user', enabled: true, isSystem: false, sortOrder: 0
	}])));
	const page = mount(Page, { target: document.body });
	try {
		flushSync();
		const edit = () => document.querySelector<HTMLButtonElement>(
			`button[aria-label="${m['admin.docs.editLabel']({ title: 'Renamed' })}"]`
		);
		await vi.waitFor(() => expect(edit()).toBeTruthy());
		edit()?.click();
		flushSync();
		const slug = Array.from(document.querySelectorAll<HTMLInputElement>('dialog input'))
			.find((field) => field.value === 'original');
		expect(slug?.readOnly).toBe(true);
	} finally {
		await unmount(page);
		vi.unstubAllGlobals();
	}
});

it('opens the saved article in its edited language through the router', async () => {
	const article = {
		id: 'intro', lang: 'fr', title: 'Bonjour', category: 'Guides', bodyMd: 'Article',
		audience: 'user', enabled: true, isSystem: false, sortOrder: 0
	};
	vi.stubGlobal('fetch', vi.fn()
		.mockResolvedValueOnce(Response.json([article]))
		.mockResolvedValueOnce(Response.json(article)));
	const page = mount(Page, { target: document.body });
	try {
		flushSync();
		const label = m['admin.docs.editLabel']({ title: article.title });
		const edit = () => document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
		await vi.waitFor(() => expect(edit()).toBeTruthy());
		edit()?.click();
		flushSync();
		const view = Array.from(document.querySelectorAll<HTMLButtonElement>('dialog button'))
			.find((button) => button.textContent?.trim() === m['docs.saveAndView']());
		if (!view) throw new Error('missing save and view action');
		view.click();
		await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/docs/intro?lang=fr'));
	} finally {
		await unmount(page);
		vi.unstubAllGlobals();
	}
});
