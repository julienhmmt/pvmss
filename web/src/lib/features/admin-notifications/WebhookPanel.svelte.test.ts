import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import WebhookHarness from './WebhookHarness.test.svelte';
import { deliveryErrorMessage, generateSecret, WebhookStore, type WebhookSettings } from './webhook.svelte';

const HOOK = {
	id: 7,
	name: 'ops',
	enabled: true,
	format: 'json' as const,
	host: 'hooks.example.test',
	hasSecret: true,
	allowPrivate: false,
	events: ['snapshot.failed']
};

const SETTINGS: WebhookSettings = {
	webhooks: [HOOK],
	max: 10,
	availableEvents: ['quota_request.created', 'quota_request.decided', 'snapshot.failed', 'cluster.unreachable', 'lease.expiring', 'lease.expired'],
	deliveries: [{ webhook: 'ops', event: 'snapshot.failed', status: 'failed', attempts: 5, createdAt: '2026-01-01T00:00:00Z', error: 'http_503' }]
};

function json(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

async function settle(): Promise<void> {
	for (let i = 0; i < 5; i += 1) {
		await Promise.resolve();
		flushSync();
	}
}

function button(label: string): HTMLButtonElement {
	const found = [...document.body.querySelectorAll('button')].find((item) => item.textContent?.trim() === label);
	if (!found) throw new Error(`no button "${label}"`);
	return found;
}

function checkbox(label: string): HTMLInputElement {
	const row = [...document.body.querySelectorAll('label')].find((item) => item.textContent?.includes(label));
	return row?.querySelector('input') as HTMLInputElement;
}

describe('WebhookPanel', () => {
	afterEach(() => {
		document.body.innerHTML = '';
		vi.restoreAllMocks();
		vi.unstubAllGlobals();
	});

	async function show(...responses: Response[]) {
		const fetchMock = vi.fn();
		for (const response of responses) fetchMock.mockResolvedValueOnce(response);
		vi.stubGlobal('fetch', fetchMock);
		const app = mount(WebhookHarness, { target: document.body });
		await settle();
		return { app, fetchMock };
	}

	async function click(label: string): Promise<void> {
		button(label).click();
		await settle();
	}

	it('lists what is stored for each webhook and the last failure', async () => {
		const { app } = await show(json(200, SETTINGS));

		const text = document.body.textContent;
		expect(text).toContain('hooks.example.test');
		expect(text).toContain(m['admin.webhook.current.secretSet']());
		expect(text).toContain(m['admin.webhook.count']({ count: 1, max: 10 }));
		expect(text).toContain(deliveryErrorMessage('http_503'));
		expect(document.body.querySelector('form')).toBeNull();
		await unmount(app);
	});

	it('says when no webhook is configured', async () => {
		const { app } = await show(json(200, { ...SETTINGS, webhooks: [] }));

		expect(document.body.textContent).toContain(m['admin.webhook.current.none']());
		await unmount(app);
	});

	it('blocks adding at the limit', async () => {
		const webhooks = Array.from({ length: 10 }, (_, index) => ({ ...HOOK, id: index + 1 }));
		const { app } = await show(json(200, { ...SETTINGS, webhooks }));

		expect(button(m['admin.webhook.add']()).disabled).toBe(true);
		await unmount(app);
	});

	it('saves edits and sends an empty url to keep the stored one', async () => {
		const { app, fetchMock } = await show(json(200, SETTINGS), json(200, SETTINGS));

		await click(m['common.edit']());
		checkbox(m['admin.webhook.event.clusterUnreachable']()).click();
		await settle();
		await click(m['common.save']());

		expect(fetchMock.mock.calls[1]?.[0]).toBe('/api/v1/admin/notifications/webhooks/7');
		const init = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(init.method).toBe('PUT');
		expect(JSON.parse(init.body as string)).toEqual({
			name: 'ops',
			enabled: true,
			format: 'json',
			url: '',
			secret: '',
			allowPrivate: false,
			events: ['snapshot.failed', 'cluster.unreachable']
		});
		expect(document.body.textContent).toContain(m['admin.webhook.saved']());
		expect(document.body.querySelector('form')).toBeNull();
		await unmount(app);
	});

	it('keeps the form when saving fails', async () => {
		const { app } = await show(json(200, SETTINGS), json(400, { code: 'webhook_address_blocked', message: 'x' }));

		await click(m['common.edit']());
		await click(m['admin.webhook.generate']());
		await click(m['common.save']());

		expect(document.body.textContent).toContain(m['error.webhook_address_blocked']());
		expect((document.body.querySelector('input[autocomplete="new-password"]') as HTMLInputElement).value).toHaveLength(64);
		await unmount(app);
	});

	it('deletes a webhook after confirmation', async () => {
		const { app, fetchMock } = await show(json(200, SETTINGS), json(200, { ...SETTINGS, webhooks: [] }));

		await click(m['common.delete']());
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const confirm = [...document.body.querySelectorAll('button')].filter((item) => item.textContent?.trim() === m['common.delete']());
		confirm.at(-1)?.click();
		await settle();

		expect((fetchMock.mock.calls[1]?.[1] as RequestInit).method).toBe('DELETE');
		expect(document.body.textContent).toContain(m['admin.webhook.current.none']());
		await unmount(app);
	});

	it('reports the outcome of a test', async () => {
		const { app } = await show(
			json(200, SETTINGS),
			json(200, { delivered: false, error: 'blocked_address' }),
			json(200, { delivered: true, error: '' })
		);

		await click(m['admin.webhook.test']());
		expect(document.body.textContent).toContain(m['admin.webhook.failure.blocked']());

		await click(m['admin.webhook.test']());
		expect(document.body.textContent).toContain(m['admin.webhook.testSent']());
		await unmount(app);
	});
});

describe('webhook store', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('exposes load and test failures', async () => {
		vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')));
		const store = new WebhookStore();
		await store.load();
		await store.test(1);
		expect(store.error).not.toBeNull();
		expect(store.testError).not.toBeNull();
		expect(store.settings).toBeNull();
	});

	it('explains every delivery error and falls back on unknown ones', () => {
		expect(deliveryErrorMessage('http_404')).toContain('404');
		expect(deliveryErrorMessage('something_new')).toBe(m['admin.webhook.failure.connection']());
		expect(deliveryErrorMessage('timeout')).toBe(m['admin.webhook.failure.timeout']());
	});

	it('generates distinct hexadecimal secrets', () => {
		expect(generateSecret()).toMatch(/^[0-9a-f]{64}$/);
		expect(generateSecret()).not.toBe(generateSecret());
	});
});
