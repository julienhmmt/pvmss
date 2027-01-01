import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { mount, tick } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import LeaseNotice from './LeaseNotice.svelte';
import type { VmLease } from './lease';

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
const chrome = vi.hoisted(() => ({ notifications: { dropLease: vi.fn() } }));
vi.mock('#lib/shared/ui/toast.svelte.js', () => ({ getToastContext: () => toast }));
vi.mock('#lib/features/chrome/chrome.svelte.js', () => ({ getChromeContext: () => chrome }));

const machine = { cluster: 'default', vmid: 101, name: 'web-02' };
const lease: VmLease = { expiresAt: '2030-01-10T12:00:00Z', stage: 'soon', since: '2030-01-03T12:00:00Z' };
const button = (): HTMLButtonElement | null => document.querySelector('[data-testid="lease-extend"]');

function respond(status: number, body: unknown): ReturnType<typeof vi.fn> {
	const fetchMock = vi.fn(() => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })));
	vi.stubGlobal('fetch', fetchMock);
	return fetchMock;
}

beforeAll(() => setLocale('en', { reload: false }));
beforeEach(() => vi.clearAllMocks());
afterEach(() => {
	document.body.innerHTML = '';
	vi.unstubAllGlobals();
});

describe('LeaseNotice', () => {
	it('extends the lease on the spot and clears the bell notice', async () => {
		const next: VmLease = { expiresAt: '2030-02-02T12:00:00Z', stage: 'active' };
		const fetchMock = respond(200, { expiresAt: next.expiresAt, lease: next });
		const onExtended = vi.fn();
		mount(LeaseNotice, { target: document.body, props: { machine, lease, onExtended } });

		expect(document.body.textContent).toContain('Expires on Jan 10, 2030');
		button()?.click();
		await vi.waitFor(() => expect(onExtended).toHaveBeenCalledWith(next));

		expect(fetchMock.mock.calls[0]?.[0]).toContain('/api/v1/vms/default/101/lease');
		expect(chrome.notifications.dropLease).toHaveBeenCalledWith('default', 101);
		expect(toast.success).toHaveBeenCalledOnce();
	});

	it('reports a refused extension and keeps the warning', async () => {
		respond(409, { error: { code: 'lease_disabled', message: 'leases are off' } });
		const onExtended = vi.fn();
		mount(LeaseNotice, { target: document.body, props: { machine, lease, onExtended } });

		button()?.click();
		await vi.waitFor(() => expect(toast.error).toHaveBeenCalledOnce());
		await tick();

		expect(onExtended).not.toHaveBeenCalled();
		expect(button()?.disabled).toBe(false);
	});

	it('hides the button from a read-only viewer', () => {
		mount(LeaseNotice, { target: document.body, props: { machine, lease, canExtend: false, onExtended: () => {} } });
		expect(button()).toBeNull();
	});
});
