import { get, post, put, ApiRequestError } from '#lib/shared/api/client.js';
import { getContext, setContext } from 'svelte';
import { m } from '#lib/paraglide/messages.js';

export const WEBHOOK_FORMATS = ['json', 'slack', 'teams', 'discord'] as const;
export type WebhookFormat = (typeof WEBHOOK_FORMATS)[number];

export interface WebhookDelivery {
	event: string;
	status: 'pending' | 'sending' | 'sent' | 'failed';
	attempts: number;
	createdAt: string;
	error: string;
}

export interface WebhookSettings {
	enabled: boolean;
	format: WebhookFormat;
	/** Host of the stored URL; the URL itself is never returned. */
	host: string;
	hasSecret: boolean;
	allowPrivate: boolean;
	events: string[];
	availableEvents: string[];
	deliveries: WebhookDelivery[];
}

/** An empty url or secret keeps the stored one. */
export interface WebhookUpdate {
	enabled: boolean;
	format: WebhookFormat;
	url: string;
	secret: string;
	allowPrivate: boolean;
	events: string[];
}

interface WebhookTestResult {
	delivered: boolean;
	error: string;
}

const PATH = '/api/v1/admin/notifications/webhook';

function messageOf(err: unknown, fallback: () => string): string {
	return err instanceof ApiRequestError ? err.message : fallback();
}

export class WebhookStore {
	settings = $state.raw<WebhookSettings | null>(null);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	saving = $state.raw(false);
	saveError = $state.raw<string | null>(null);
	saved = $state.raw(false);
	testing = $state.raw(false);
	testError = $state.raw<string | null>(null);
	testResult = $state.raw<WebhookTestResult | null>(null);

	async load(): Promise<void> {
		this.loading = true;
		this.error = null;
		try {
			this.settings = await get<WebhookSettings>(PATH);
		} catch (err) {
			this.error = messageOf(err, m['admin.webhook.loadError']);
		} finally {
			this.loading = false;
		}
	}

	async save(update: WebhookUpdate): Promise<boolean> {
		this.saving = true;
		this.saveError = null;
		this.saved = false;
		this.testResult = null;
		this.testError = null;
		try {
			this.settings = await put<WebhookSettings>(PATH, update);
			this.saved = true;
		} catch (err) {
			this.saveError = messageOf(err, m['admin.webhook.saveError']);
		} finally {
			this.saving = false;
		}
		return this.saved;
	}

	async test(): Promise<void> {
		this.testing = true;
		this.testResult = null;
		this.testError = null;
		this.saved = false;
		try {
			this.testResult = await post<WebhookTestResult>(`${PATH}/test`);
		} catch (err) {
			this.testError = messageOf(err, m['admin.webhook.testError']);
		} finally {
			this.testing = false;
		}
	}
}

/** Says why a delivery failed, from the server's short code. */
export function deliveryErrorMessage(code: string): string {
	if (code.startsWith('http_')) return m['admin.webhook.failure.http']({ status: code.slice('http_'.length) });
	const messages: Record<string, () => string> = {
		blocked_address: m['admin.webhook.failure.blocked'],
		tls_failed: m['admin.webhook.failure.tls'],
		timeout: m['admin.webhook.failure.timeout'],
		dns_failed: m['admin.webhook.failure.dns'],
		interrupted: m['admin.webhook.failure.interrupted'],
		expired: m['admin.webhook.failure.expired'],
		invalid_config: m['admin.webhook.failure.config']
	};
	return (messages[code] ?? m['admin.webhook.failure.connection'])();
}

/** 32 random bytes in hexadecimal, for the signing secret. */
export function generateSecret(): string {
	return Array.from(crypto.getRandomValues(new Uint8Array(32)), (byte) => byte.toString(16).padStart(2, '0')).join('');
}

const WEBHOOK_CONTEXT_KEY = Symbol('admin-webhook');

export function setWebhookContext(): WebhookStore {
	const store = new WebhookStore();
	setContext(WEBHOOK_CONTEXT_KEY, store);
	return store;
}

export function getWebhookContext(): WebhookStore {
	return getContext<WebhookStore>(WEBHOOK_CONTEXT_KEY);
}
