import { expect, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './csrf';

export async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', {
		data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
	});
	expect(response.status()).toBe(200);
}

export async function signInAdmin(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(response.status()).toBe(200);
}

/** Changes the default cluster's policy, signed in as the administrator. */
export async function setPolicy(request: APIRequestContext, patch: { gabarit?: object; quota?: object }): Promise<void> {
	await signInAdmin(request);
	const response = await request.put('/api/v1/admin/policy', {
		headers: await csrfHeaders(request),
		data: { cluster: 'default', ...patch }
	});
	expect(response.status(), await response.text()).toBe(200);
}
