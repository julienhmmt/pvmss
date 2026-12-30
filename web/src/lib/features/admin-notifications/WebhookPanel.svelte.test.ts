import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import WebhookHarness from './WebhookHarness.test.svelte';
import { deliveryErrorMessage, generateSecret, WebhookStore, type WebhookSettings } from './webhook.svelte';

const SETTINGS: WebhookSettings = {
	enabled: true,
	format: 'json',
	host: 'hooks.example.test',
	hasSecret: true,
	allowPrivate: false,
	events: ['snapshot.failed'],
	availableEvents: ['quota_request.created', 'quota_request.decided', 'snapshot.failed', 'cluster.unreachable', 'lease.expiring', 'lease.expired'],
	deliveries: [{ event: 'snapshot.failed', status: 'failed', attempts: 5, createdAt: '2026-01-01T00:00:00Z', error: 'http_503' }]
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

	it('shows the stored host, the selected events and the last failure', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(json(200, SETTINGS)));
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		expect(document.body.textContent).toContain('hooks.example.test');
		expect(document.body.textContent).toContain(deliveryErrorMessage('http_503'));
		expect(checkbox(m['admin.webhook.event.snapshotFailed']()).checked).toBe(true);
		expect(checkbox(m['admin.webhook.event.clusterUnreachable']()).checked).toBe(false);
		expect(checkbox(m['admin.webhook.event.leaseExpiring']()).checked).toBe(false);
		expect(checkbox(m['admin.webhook.event.leaseExpired']()).checked).toBe(false);
		expect(button(m['common.save']()).disabled).toBe(true);
		await unmount(app);
	});

	it('summarizes the stored configuration and ignores unsaved edits', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(json(200, SETTINGS)));
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		const summary = () => document.body.querySelector('[data-testid="webhook-summary"]')?.textContent ?? '';
		expect(summary()).toContain(m['admin.webhook.current.on']());
		expect(summary()).toContain('hooks.example.test');
		expect(summary()).toContain(m['admin.webhook.current.secretSet']());
		expect(summary()).toContain(m['admin.webhook.event.snapshotFailed']());
		expect(summary()).not.toContain(m['admin.webhook.event.clusterUnreachable']());

		checkbox(m['admin.webhook.event.clusterUnreachable']()).click();
		await settle();
		expect(summary()).not.toContain(m['admin.webhook.event.clusterUnreachable']());
		await unmount(app);
	});

	it('says when no webhook is configured', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(json(200, { ...SETTINGS, enabled: false, host: '', hasSecret: false, events: [] })));
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		expect(document.body.textContent).toContain(m['admin.webhook.current.none']());
		await unmount(app);
	});

	it('saves edits, sends an empty url to keep the stored one, and blocks the test meanwhile', async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValueOnce(json(200, SETTINGS))
			.mockResolvedValueOnce(json(200, { ...SETTINGS, events: ['snapshot.failed', 'cluster.unreachable'] }));
		vi.stubGlobal('fetch', fetchMock);
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		checkbox(m['admin.webhook.event.clusterUnreachable']()).click();
		await settle();
		expect(button(m['admin.webhook.test']()).disabled).toBe(true);

		button(m['common.save']()).click();
		await settle();

		const init = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(init.method).toBe('PUT');
		expect(JSON.parse(init.body as string)).toEqual({
			enabled: true,
			format: 'json',
			url: '',
			secret: '',
			allowPrivate: false,
			events: ['snapshot.failed', 'cluster.unreachable']
		});
		expect(document.body.textContent).toContain(m['admin.webhook.saved']());
		expect(button(m['admin.webhook.test']()).disabled).toBe(false);
		await unmount(app);
	});

	it('keeps the edits when saving fails', async () => {
		vi.stubGlobal(
			'fetch',
			vi
				.fn()
				.mockResolvedValueOnce(json(200, SETTINGS))
				.mockResolvedValueOnce(json(400, { code: 'webhook_address_blocked', message: 'x' }))
		);
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		button(m['admin.webhook.generate']()).click();
		await settle();
		button(m['common.save']()).click();
		await settle();

		expect(document.body.textContent).toContain(m['error.webhook_address_blocked']());
		expect((document.body.querySelector('input[autocomplete="new-password"]') as HTMLInputElement).value).toHaveLength(64);
		await unmount(app);
	});

	it('reports the outcome of a test', async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValueOnce(json(200, SETTINGS))
			.mockResolvedValueOnce(json(200, { delivered: false, error: 'blocked_address' }))
			.mockResolvedValueOnce(json(200, { delivered: true, error: '' }));
		vi.stubGlobal('fetch', fetchMock);
		const app = mount(WebhookHarness, { target: document.body });
		await settle();

		button(m['admin.webhook.test']()).click();
		await settle();
		expect(document.body.textContent).toContain(m['admin.webhook.failure.blocked']());

		button(m['admin.webhook.test']()).click();
		await settle();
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
		await store.test();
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
