import { expect, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './csrf';

/** Realms are opt-in: discover them as the local administrator, then switch one on. */
export async function enableRealm(request: APIRequestContext, cluster: string, realm: string): Promise<void> {
	const login = await request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(login.status()).toBe(200);
	expect((await request.get(`/api/v1/admin/clusters/${cluster}/realms`)).status()).toBe(200);
	const change = await request.put(`/api/v1/admin/clusters/${cluster}/realms/${realm}`, { headers: await csrfHeaders(request), data: { enabled: true } });
	expect(change.status(), await change.text()).toBe(200);
}
