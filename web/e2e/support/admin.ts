import { expect, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './csrf';

export async function signInAdmin(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(response.status()).toBe(200);
}

export async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', {
		data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
	});
	expect(response.status()).toBe(200);
}

/** Saves part of the default cluster's policy, as the signed-in administrator. */
export async function savePolicy(request: APIRequestContext, body: object): Promise<void> {
	const response = await request.put('/api/v1/admin/policy', {
		headers: await csrfHeaders(request),
		data: { cluster: 'default', ...body }
	});
	expect(response.status(), await response.text()).toBe(200);
}

/** Approves a node, storage and bridge, so a spec can create VMs on a fresh database. */
export async function approveHosting(request: APIRequestContext): Promise<void> {
	// Listing runs discovery; an undiscovered resource cannot be toggled.
	for (const path of ['/api/v1/admin/storages?cluster=default', '/api/v1/admin/bridges?cluster=default']) {
		expect((await request.get(path)).status(), path).toBe(200);
	}
	for (const [path, body] of [
		['/api/v1/admin/nodes/toggle', { name: 'pve-node-02' }],
		['/api/v1/admin/storages/toggle', { name: 'ceph-data', node: 'pve-node-02' }],
		['/api/v1/admin/bridges/toggle', { name: 'vmbr2', node: 'pve-node-02' }]
	] as const) {
		const response = await request.post(path, {
			headers: await csrfHeaders(request),
			data: { cluster: 'default', enabled: true, ...body }
		});
		expect(response.status(), path).toBe(200);
	}
}
