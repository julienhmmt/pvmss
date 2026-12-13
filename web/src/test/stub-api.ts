import { vi } from 'vitest';
import { ApiRequestError } from '#lib/shared/api/client.js';

const json = (status: number, body: unknown) =>
	new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

/** Every request succeeds with `body`; returns the mock so tests can check what was sent. */
export function stubApiOk(body: unknown = {}) {
	const fetchMock = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(json(200, body)));
	vi.stubGlobal('fetch', fetchMock);
	return fetchMock;
}

/** Every request fails with an API error carrying `message`. */
export function stubApiError(message = 'refused', status = 409, code = 'refused') {
	vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(json(status, { code, message, error: { code, message } }))));
}

export function sent(fetchMock: ReturnType<typeof stubApiOk>): string[] {
	return fetchMock.mock.calls.map(([url, init]) => `${init?.method ?? 'GET'} ${url}`);
}

/** What a store shows for `stubApiError`: the client localizes by code, not by server text. */
export const apiErrorText = (code = 'refused') => new ApiRequestError(409, code, '').message;
