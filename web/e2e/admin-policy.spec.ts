import { expect, test, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './support/csrf';
import { deleteVmsByPrefix } from './support/vms';

async function signInAdmin(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(response.status()).toBe(200);
}

async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', { data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' } });
	expect(response.status()).toBe(200);
}

async function savePolicy(request: APIRequestContext, body: object): Promise<void> {
	const response = await request.put('/api/v1/admin/policy', {
		headers: await csrfHeaders(request),
		data: { cluster: 'default', ...body }
	});
	expect(response.status()).toBe(200);
}

// The seed (server/cmd/pvemock/seed.go) approves no bridge, so on a fresh database no node can host
// a VM. Approve what pve-node-02 needs (admin-catalog.spec.ts does the same
// through the UI) so this file does not depend on running after it. Toggles
// are idempotent and left on: later specs rely on that approved state.
async function approveNode02Hosting(request: APIRequestContext): Promise<void> {
	// Listing runs discovery; an undiscovered resource cannot be toggled (404).
	for (const path of ['/api/v1/admin/storages?cluster=default', '/api/v1/admin/bridges?cluster=default']) {
		expect((await request.get(path)).status(), path).toBe(200);
	}
	// pve-node-02 is online and carries ceph-data (images) and vmbr2 in the
	// mock dataset; pve-node-03 is offline and has no VM-capable storage.
	for (const [path, body] of [
		['/api/v1/admin/nodes/toggle', { cluster: 'default', name: 'pve-node-02', enabled: true }],
		['/api/v1/admin/storages/toggle', { cluster: 'default', name: 'ceph-data', node: 'pve-node-02', enabled: true }],
		['/api/v1/admin/bridges/toggle', { cluster: 'default', name: 'vmbr2', node: 'pve-node-02', enabled: true }]
	] as const) {
		const response = await request.post(path, { headers: await csrfHeaders(request), data: body });
		expect(response.status(), path).toBe(200);
	}
}

test.describe('T12 admin policy', () => {
	test.describe.configure({ mode: 'serial' });

	test.beforeAll(async ({ request }) => {
		await signInAdmin(request);
		await approveNode02Hosting(request);
	});

	// Policy is global server state. Restore the defaults after the file so a
	// failure part-way through a test cannot leave a lowered gabarit or quota
	// behind and block every later spec's VM creation. The capacity test also
	// creates VMs through the API; remove them so they do not inflate the
	// counts vm-list asserts on.
	test.afterAll(async ({ request }) => {
		await signInAdmin(request);
		await savePolicy(request, { gabarit: { maxDiskPerVmGb: 500 } });
		await savePolicy(request, { quota: { maxVmPerUser: -1 } });
		// The capacity test lowers pve-node-02's vCPU ceiling; lift it even if
		// the test failed before its own reset.
		await request.put('/api/v1/admin/policy/nodes/pve-node-02', {
			headers: await csrfHeaders(request),
			data: { cluster: 'default', maxVcpus: 0 }
		});
		await signInAlice(request);
		await deleteVmsByPrefix(request, 'capacity-demo');
	});

	test('admin lowers a gabarit and creation is refused before a task is accepted', async ({ page }) => {
		await signInAdmin(page.request);
		// Fill only after the policy loaded: the load resets the form and would
		// discard an earlier edit, so no PUT would ever be sent.
		const loaded = page.waitForResponse((r) => r.url().includes('/api/v1/admin/policy') && r.request().method() === 'GET');
		await page.goto('/admin/policy');
		await loaded;
		// The form autosaves after a short debounce; wait for the PUT to land.
		const saved = page.waitForResponse((r) => r.url().includes('/api/v1/admin/policy') && r.request().method() === 'PUT');
		await page.getByLabel('Maximum disk per VM (GB)').fill('10');
		expect((await saved).ok()).toBe(true);
		await expect(page.getByTestId('policy-save-status')).toHaveAttribute('data-status', 'saved');

		await signInAlice(page.request);
		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', name: 'policy-gabarit-demo', profileId: 'small' }
		});
		expect(response.status()).toBe(400);
		expect(((await response.json()) as { code: string }).code).toBe('gabarit_exceeded');

		// Restore straight away - the lowered gabarit blocks every later create.
		await signInAdmin(page.request);
		await savePolicy(page.request, { gabarit: { maxDiskPerVmGb: 500 } });
	});

	test('admin quota is reflected by list and rejects the next creation', async ({ page }) => {
		await signInAdmin(page.request);
		await savePolicy(page.request, { quota: { maxVmPerUser: 1 } });
		await signInAlice(page.request);
		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', name: 'policy-quota-demo', profileId: 'small' }
		});
		expect(response.status()).toBe(400);
		expect(((await response.json()) as { code: string }).code).toBe('quota_exceeded');
		await signInAdmin(page.request);
		await savePolicy(page.request, { quota: { maxVmPerUser: -1 } });
	});

	test('node capacity is enforced for creation and hardware growth', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/policy/nodes');
		await expect(page.getByRole('heading', { name: 'Node capacity' })).toBeVisible();
		const nodesResponse = await page.request.get('/api/v1/admin/policy/nodes?cluster=default');
		expect(nodesResponse.status()).toBe(200);
		const list = (await nodesResponse.json()) as { nodes: Array<{ node: string; usedVcpus: number }> };
		const node = list.nodes.find((item) => item.node === 'pve-node-02');
		expect(node).toBeDefined();
		const capacityResponse = await page.request.put('/api/v1/admin/policy/nodes/pve-node-02', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', maxVcpus: (node?.usedVcpus ?? 0) + 1 }
		});
		expect(capacityResponse.status()).toBe(200);
		await signInAlice(page.request);
		const first = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: {
				cluster: 'default', name: 'capacity-demo-one', node: 'pve-node-02', cpuCores: 1, memoryMB: 1024,
				disk: { storage: 'ceph-data', sizeGB: 10 }, network: [{ bridge: 'vmbr2', model: 'virtio' }]
			}
		});
		expect(first.status()).toBe(202);
		const accepted = (await first.json()) as { vmid: number; upid: string };
		await expect
			.poll(async () => {
				const task = await page.request.get(`/api/v1/tasks/${encodeURIComponent(accepted.upid)}?cluster=default`);
				return ((await task.json()) as { state: string }).state;
			}, { timeout: 15_000 })
			.toBe('ok');
		const second = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: {
				cluster: 'default', name: 'capacity-demo-two', node: 'pve-node-02', cpuCores: 1, memoryMB: 1024,
				disk: { storage: 'ceph-data', sizeGB: 10 }, network: [{ bridge: 'vmbr2', model: 'virtio' }]
			}
		});
		expect(second.status()).toBe(400);
		expect(((await second.json()) as { code: string }).code).toBe('capacity_exceeded');
		const hardware = await page.request.put(`/api/v1/vms/default/${accepted.vmid}/hardware`, {
			headers: await csrfHeaders(page.request),
			data: { sockets: 1, cores: 4, memoryMB: 1024 }
		});
		expect(hardware.status()).toBe(400);
		expect(((await hardware.json()) as { code: string }).code).toBe('capacity_exceeded');
		await signInAdmin(page.request);
		const reset = await page.request.put('/api/v1/admin/policy/nodes/pve-node-02', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', maxVcpus: 0 }
		});
		expect(reset.status()).toBe(200);
	});
});
