import { describe, it, expect, vi, afterEach } from 'vitest';
import { mount, tick, unmount } from 'svelte';
import { page } from '../test/app-state';
import { m } from '#lib/paraglide/messages.js';
import TestWrapper from '../test/TestWrapper.svelte';

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('PVMSS web shell smoke test', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('mounts one signed-in sidebar across desktop and mobile breakpoints', async () => {
		const desktop = Object.assign(new EventTarget(), { matches: true });
		const matchMedia = window.matchMedia.bind(window);
		vi.stubGlobal('matchMedia', (query: string) => (query === '(min-width: 900px)' ? desktop : matchMedia(query)));
		const fetchMock = vi.fn((url: string) => {
			if (url.startsWith('/api/v1/auth/me')) return Promise.resolve(jsonResponse(200, { username: 'alice', isAdmin: false }));
			if (url.startsWith('/api/v1/vms?')) return Promise.resolve(jsonResponse(200, { items: [], total: 0 }));
			return Promise.resolve(jsonResponse(404, { code: 'not_found' }));
		});
		vi.stubGlobal('fetch', fetchMock);

		const app = mount(TestWrapper, { target: document.body });
		const sidebars = () => document.querySelectorAll('[data-testid="app-sidebar"]');
		try {
			await vi.waitFor(() => expect(sidebars()).toHaveLength(1));
			expect(sidebars()[0]?.closest('dialog')).toBeNull();
			expect(fetchMock.mock.calls.filter(([url]) => url === '/api/v1/vms?pageSize=1')).toHaveLength(1);
			const button = document.querySelector<HTMLButtonElement>('[data-testid="sidebar-menu-button"]');
			for (const matches of [false, true]) {
				desktop.matches = matches;
				desktop.dispatchEvent(Object.assign(new Event('change'), { matches }));
				await tick();
				expect(sidebars()).toHaveLength(1);
				expect(Boolean(sidebars()[0]?.closest('dialog'))).toBe(!matches);
				if (!matches) {
					button?.click();
					await tick();
					expect(sidebars()[0]?.closest('dialog')?.open).toBe(true);
				}
			}
			expect(button?.getAttribute('aria-expanded')).toBe('false');
		} finally {
			await unmount(app);
		}
	});

	it('renders the placeholder heading in the layout', async () => {
		// The layout polls /health, loads the session and reads the version on
		// mount - stub them so the smoke test never touches the network.
		vi.stubGlobal(
			'fetch',
			vi.fn((input: RequestInfo | URL) => {
				const path = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
				if (path.startsWith('/api/v1/auth/me')) {
					return Promise.resolve(jsonResponse(401, { code: 'unauthorized', message: 'not logged in' }));
				}
				if (path.startsWith('/api/v1/public/version')) {
					return Promise.resolve(jsonResponse(200, { version: '0.0.0-test' }));
				}
				if (path.startsWith('/health')) {
					return Promise.resolve(
						jsonResponse(200, { status: 'ok', checks: {}, demoMode: true, timestamp: '2026-01-01T00:00:00Z' })
					);
				}
				return Promise.resolve(jsonResponse(404, { code: 'not_found', message: 'unexpected path' }));
			})
		);

		const app = mount(TestWrapper, { target: document.body });

		expect(document.body.textContent ?? '').toContain('Proxmox VM Self-Service (PVMSS)');
		// Unmount so status.stop() clears the /health interval - otherwise it
		// keeps polling (stubbed) fetch for the rest of the suite.
		await unmount(app);
	});
});

it('offers a session retry on protected pages before asking visitors to sign in', async () => {
	const path = page.url.pathname;
	page.url.pathname = '/vms';
	const me = vi.fn<() => Promise<Response>>()
		.mockRejectedValueOnce(new TypeError('offline'))
		.mockResolvedValueOnce(jsonResponse(401, { code: 'unauthenticated' }));
	vi.stubGlobal('fetch', (url: string) => url === '/api/v1/auth/me'
		? me()
		: Promise.resolve(jsonResponse(404, { code: 'not_found' })));
	const app = mount(TestWrapper, { target: document.body });
	try {
		await vi.waitFor(() => expect(document.body.textContent).toContain(m['auth.sessionUnavailable']()));
		expect(document.body.textContent).not.toContain(m['auth.requiredTitle']());
		const retry = Array.from(document.querySelectorAll('main button'))
			.find((button) => button.textContent?.trim() === m['common.retry']());
		if (!(retry instanceof HTMLButtonElement)) throw new Error('missing retry');
		retry.click();
		await vi.waitFor(() => expect(document.body.textContent).toContain(m['auth.requiredTitle']()));
		expect(me).toHaveBeenCalledTimes(2);
	} finally {
		await unmount(app);
		page.url.pathname = path;
		vi.unstubAllGlobals();
	}
});
