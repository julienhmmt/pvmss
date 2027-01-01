import { expect, test, type APIRequestContext } from '@playwright/test';
import { approveHosting, savePolicy, signInAdmin, signInAlice } from './support/admin';
import { csrfHeaders } from './support/csrf';
import { deleteVmsByPrefix } from './support/vms';

const prefix = 'web-e2e-poolcap';

async function create(request: APIRequestContext, name: string) {
	return request.post('/api/v1/vms', {
		headers: await csrfHeaders(request),
		data: { cluster: 'default', name, profileId: 'small' }
	});
}

test.describe('Pool vCPU and memory limits', () => {
	test.describe.configure({ mode: 'serial' });

	test.beforeAll(async ({ request }) => {
		await signInAdmin(request);
		await approveHosting(request);
	});

	test.afterAll(async ({ request }) => {
		await signInAlice(request);
		await deleteVmsByPrefix(request, prefix);
		await signInAdmin(request);
		await savePolicy(request, { quota: { maxPoolVcpus: 0, maxPoolMemoryMB: 0 } });
	});

	for (const [label, quota, message] of [
		['vCPU', { maxPoolVcpus: 1, maxPoolMemoryMB: 0 }, /cpu/i],
		['memory', { maxPoolVcpus: 0, maxPoolMemoryMB: 1 }, /memory|ram/i]
	] as const) {
		test(`a ${label} limit refuses a new machine, and lifting it allows it`, async ({ page }) => {
			await signInAdmin(page.request);
			await savePolicy(page.request, { quota });
			await signInAlice(page.request);
			const name = `${prefix}-${label.toLowerCase()}`;
			const refused = await create(page.request, name);
			expect(refused.status()).toBeGreaterThanOrEqual(400);
			expect(refused.status()).toBeLessThan(500);
			expect(await refused.text()).toMatch(message);

			await signInAdmin(page.request);
			await savePolicy(page.request, { quota: { maxPoolVcpus: 0, maxPoolMemoryMB: 0 } });
			await signInAlice(page.request);
			const accepted = await create(page.request, name);
			expect(accepted.status()).toBe(202);
			const { upid } = (await accepted.json()) as { upid: string };
			await expect
				.poll(async () => {
					const task = await page.request.get(`/api/v1/tasks/${encodeURIComponent(upid)}?cluster=default`);
					return ((await task.json()) as { state: string }).state;
				})
				.not.toBe('running');
		});
	}

	test('the administrator sets a pool limit on the policy page', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/policy');
		await page.getByRole('spinbutton', { name: 'Pool vCPUs' }).fill('64');
		await page.getByTestId('policy-save').click();
		await expect(page.getByTestId('policy-save-status')).toHaveAttribute('data-status', 'saved');
		await page.reload();
		await expect(page.getByRole('spinbutton', { name: 'Pool vCPUs' })).toHaveValue('64');
	});
});
