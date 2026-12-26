import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiRequestError, UNAUTHORIZED_EVENT, del, get, patch, post, put } from './client';
import { m } from '#lib/paraglide/messages.js';
import { setLocale } from '#lib/paraglide/runtime.js';

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

afterEach(() => vi.unstubAllGlobals());

describe('get', () => {
	it('returns parsed JSON on 200', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(200, { ok: true })));
		await expect(get('/api/v1/foo')).resolves.toEqual({ ok: true });
	});

	it('returns undefined on 204', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })));
		await expect(get('/api/v1/foo')).resolves.toBeUndefined();
	});

	it.each(['en', 'fr'] as const)('localizes structured permission failures in %s at the API boundary', async (locale) => {
		await setLocale(locale, { reload: false });
		const details: { privilege: string; path: string } = { privilege: 'VM.Migrate', path: '/vms/100' };
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(502, {
			code: 'cluster_permission_denied', message: 'different server wording', ...details
		})));
		await expect(get('/api/v1/foo')).rejects.toMatchObject({
			code: 'cluster_permission_denied', ...details, message: m['error.cluster_permission_denied'](details)
		});
	});

	it('localizes the message and keeps the server text and request id for support', async () => {
		await setLocale('fr', { reload: false });
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: 'not_found', message: 'vm 999 not found' }), {
			status: 404, headers: { 'Content-Type': 'application/json', 'X-Request-Id': 'req-7' }
		})));
		await expect(get('/api/v1/foo')).rejects.toMatchObject({
			message: m['error.not_found'](), serverMessage: 'vm 999 not found', requestId: 'req-7'
		});
	});

	it('falls back to the generic message for JSON that is not our envelope', async () => {
		await setLocale('en', { reload: false });
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(502, { error: 'bad gateway' })));
		await expect(get('/api/v1/foo')).rejects.toMatchObject({ code: 'unknown_error', message: m['error.generic']() });
	});

	it('throws ApiRequestError on non-2xx', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(404, { code: 'not_found', message: 'gone' })));
		await expect(get('/api/v1/foo')).rejects.toThrow(ApiRequestError);
	});

	it('announces a 401 to the shell and still rejects', async () => {
		const listener = vi.fn();
		globalThis.addEventListener(UNAUTHORIZED_EVENT, listener);
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(401, { code: 'unauthenticated', message: 'authentication required' })));
		await expect(get('/api/v1/foo')).rejects.toMatchObject({ status: 401 });
		globalThis.removeEventListener(UNAUTHORIZED_EVENT, listener);
		expect(listener).toHaveBeenCalledTimes(1);
	});

	it('does not treat a wrong password (401 invalid_credentials) as an expired session', async () => {
		const listener = vi.fn();
		globalThis.addEventListener(UNAUTHORIZED_EVENT, listener);
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse(401, { code: 'invalid_credentials', message: 'invalid credentials' })));
		await expect(get('/api/v1/auth/password')).rejects.toMatchObject({ status: 401 });
		globalThis.removeEventListener(UNAUTHORIZED_EVENT, listener);
		expect(listener).not.toHaveBeenCalled();
	});

	it('throws with generic envelope when body is not JSON', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('not json', { status: 500 })));
		await expect(get('/api/v1/foo')).rejects.toThrow(m['error.generic']());
	});
});

describe('post', () => {
	it('sends POST without body when body is undefined', async () => {
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await post('/api/v1/foo');
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe('POST');
		expect(init.body).toBeUndefined();
	});

	it('sends POST with JSON body', async () => {
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await post('/api/v1/foo', { name: 'test' });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe('POST');
		expect(init.body).toBe(JSON.stringify({ name: 'test' }));
	});
});

describe('del', () => {
	it('sends DELETE', async () => {
		const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
		vi.stubGlobal('fetch', fetchMock);
		await del('/api/v1/foo');
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe('DELETE');
	});
});

describe('put', () => {
	it('sends PUT with JSON body', async () => {
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await put('/api/v1/foo', { name: 'test' });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe('PUT');
		expect(init.body).toBe(JSON.stringify({ name: 'test' }));
	});
});

describe('patch', () => {
	it('sends PATCH with JSON body', async () => {
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await patch('/api/v1/foo', { name: 'test' });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe('PATCH');
		expect(init.body).toBe(JSON.stringify({ name: 'test' }));
	});
});

describe('CSRF', () => {
	it('adds X-CSRF-Token header when cookie is present', async () => {
		vi.stubGlobal('document', { cookie: 'pvmss_csrf=test-token; path=/' });
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await post('/api/v1/foo', { x: 1 });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		const headers = init.headers as Record<string, string>;
		expect(headers['X-CSRF-Token']).toBe('test-token');
	});

	it('omits X-CSRF-Token header when cookie is absent', async () => {
		vi.stubGlobal('document', { cookie: '' });
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await post('/api/v1/foo', { x: 1 });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		const headers = init.headers as Record<string, string>;
		expect(headers['X-CSRF-Token']).toBeUndefined();
	});
});

describe('ApiRequestError', () => {
	it('carries status, code, a localized message, the server text and retryAfterSeconds', () => {
		const err = new ApiRequestError(429, 'rate_limited', 'slow down', 30);
		expect(err.status).toBe(429);
		expect(err.code).toBe('rate_limited');
		expect(err.message).toBe(m['error.rate_limited']());
		expect(err.serverMessage).toBe('slow down');
		expect(err.retryAfterSeconds).toBe(30);
		expect(err.name).toBe('ApiRequestError');
	});
});

describe('CSRF recovery', () => {
	it('returns the failure without reloading the form or replaying the write', async () => {
		const reload = vi.fn();
		vi.stubGlobal('location', { reload });
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(403, { code: 'invalid_csrf_token', message: 'csrf mismatch' }));
		vi.stubGlobal('fetch', fetchMock);

		await expect(post('/api/v1/foo', { name: 'draft' })).rejects.toMatchObject({
			code: 'invalid_csrf_token',
			message: m['error.invalid_csrf_token']()
		});
		expect(fetchMock).toHaveBeenCalledOnce();
		expect(reload).not.toHaveBeenCalled();
	});

	it('does not reload on a 403 with a different code', async () => {
		const reload = vi.fn();
		vi.stubGlobal('location', { reload });
		vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
			jsonResponse(403, { code: 'forbidden', message: 'not allowed' }),
		));
		await expect(get('/api/v1/foo')).rejects.toMatchObject({ code: 'forbidden', serverMessage: 'not allowed' });
		expect(reload).not.toHaveBeenCalled();
	});
});

describe('getCookie no-document guard', () => {
	it('omits X-CSRF-Token header when document is undefined (SSR)', async () => {
		// withCSRF reads document.cookie; when document is undefined it returns
		// the options unchanged. Stub document to undefined to exercise the guard.
		vi.stubGlobal('document', undefined);
		const fetchMock = vi.fn().mockResolvedValue(jsonResponse(200, { ok: true }));
		vi.stubGlobal('fetch', fetchMock);
		await post('/api/v1/foo', { x: 1 });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		const headers = init.headers as Record<string, string>;
		expect(headers['X-CSRF-Token']).toBeUndefined();
	});
});
