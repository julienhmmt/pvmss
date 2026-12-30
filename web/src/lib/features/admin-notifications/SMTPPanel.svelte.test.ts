import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import SMTPPanel from './SMTPPanel.svelte';

const EMPTY = { enabled: false, host: '', port: 587, from: '', admin: '', username: '', hasPassword: false, allowPrivate: false };

async function show(body: unknown) {
	vi.stubGlobal(
		'fetch',
		vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
	);
	const app = mount(SMTPPanel, { target: document.body });
	for (let i = 0; i < 5; i += 1) {
		await Promise.resolve();
		flushSync();
	}
	return app;
}

function button(label: string): HTMLButtonElement | undefined {
	return [...document.body.querySelectorAll('button')].find((item) => item.textContent?.trim() === label);
}

describe('SMTPPanel', () => {
	afterEach(() => {
		document.body.innerHTML = '';
		vi.unstubAllGlobals();
	});

	it('says when email is not configured and hides the form', async () => {
		const app = await show(EMPTY);

		expect(document.body.textContent).toContain(m['admin.notifications.notConfigured']());
		expect(document.body.querySelector('form')).toBeNull();
		button(m['admin.smtp.configure']())?.click();
		flushSync();
		expect(document.body.querySelector('form')).not.toBeNull();
		await unmount(app);
	});

	it('shows the stored relay without opening the form', async () => {
		const app = await show({ ...EMPTY, enabled: true, host: 'mail.example.test', hasPassword: true });

		expect(document.body.textContent).toContain('mail.example.test:587');
		expect(document.body.textContent).toContain(m['admin.webhook.current.on']());
		expect(button(m['admin.webhook.test']())).toBeDefined();
		expect(document.body.querySelector('form')).toBeNull();
		await unmount(app);
	});
});
