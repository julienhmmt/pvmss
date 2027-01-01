import { test, expect } from '@playwright/test';
import { setPolicy, signInAlice } from './support/auth';
import { csrfHeaders } from './support/csrf';
import { deleteVmsByPrefix } from './support/vms';

// alice already uses more than 1 vCPU and 1 GB, so both limits are full.
test.describe('Pool vCPU and memory limits', () => {
	test.afterAll(async ({ playwright, baseURL }) => {
		const request = await playwright.request.newContext({ baseURL: baseURL! });
		await setPolicy(request, { quota: { maxPoolVcpus: 0, maxPoolMemoryMB: 0 } });
		await signInAlice(request);
		await deleteVmsByPrefix(request, 'limit-e2e');
		await request.dispose();
	});

	for (const [name, quota] of [
		['vcpu', { maxPoolVcpus: 1, maxPoolMemoryMB: 0 }],
		['memory', { maxPoolVcpus: 0, maxPoolMemoryMB: 1024 }]
	] as const) {
		test(`a full ${name} limit refuses creation and duplication`, async ({ page }) => {
			await setPolicy(page.request, { quota });
			await signInAlice(page.request);

			const created = await page.request.post('/api/v1/vms', {
				headers: await csrfHeaders(page.request),
				data: { cluster: 'default', name: `limit-e2e-${name}`, profileId: 'small' }
			});
			expect(created.status(), await created.text()).toBeGreaterThanOrEqual(400);
			expect(created.status()).toBeLessThan(500);

			const cloned = await page.request.post('/api/v1/vms/default/115/clone', {
				headers: await csrfHeaders(page.request),
				data: { name: `limit-e2e-${name}-copy` }
			});
			expect(cloned.status(), await cloned.text()).toBeGreaterThanOrEqual(400);
			expect(cloned.status()).toBeLessThan(500);

			await page.goto('/vms/create');
			await page.getByRole('button', { name: /Simple/ }).click();
			await page.getByRole('radio', { name: /Small/ }).check();
			await page.getByLabel('Name').fill(`limit-e2e-${name}-ui`);
			const submit = page.getByRole('button', { name: 'Create this machine' });
			if (await submit.isEnabled()) await submit.click();
			await expect(page).toHaveURL(/\/vms\/create/);
			await expect(page.getByText(/limit|quota/i).first()).toBeVisible();
		});
	}
});
