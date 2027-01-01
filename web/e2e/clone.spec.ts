import { test, expect } from '@playwright/test';
import { signInAlice } from './support/auth';
import { cleanupCreatedVms, createVm, deleteVmsByPrefix } from './support/vms';

// A duplication is finished by the server: closing the page must not stop it.
test.describe('Duplicating a machine', () => {
	test.afterAll(async ({ playwright, baseURL }) => {
		const request = await playwright.request.newContext({ baseURL: baseURL! });
		await signInAlice(request);
		await deleteVmsByPrefix(request, 'clone-e2e');
		await cleanupCreatedVms(request);
		await request.dispose();
	});

	test('finishes after the page is closed', async ({ context }) => {
		const page = await context.newPage();
		await signInAlice(page.request);
		const source = await createVm(page.request, 'clone-e2e-source');

		await page.goto(`/vms/default/${source.vmid}`);
		await page.getByRole('button', { name: /More|actions/i }).first().click();
		await page.getByTestId('vm-menu-clone').click();
		const dialog = page.getByRole('dialog');
		await dialog.getByLabel('Name of the copy').fill('clone-e2e-copy');
		const accepted = page.waitForResponse((response) => response.url().endsWith('/clone'));
		await dialog.getByRole('button', { name: 'Duplicate' }).click();
		expect((await accepted).status()).toBe(202);
		await page.close();

		const later = await context.newPage();
		await expect
			.poll(async () => {
				const response = await later.request.get('/api/v1/vm-creations');
				const body = await response.text();
				return body.includes('clone-e2e-copy') && !body.includes('"running"');
			}, { timeout: 20_000 })
			.toBe(true);
		await later.goto('/vms?cluster=default&search=clone-e2e-copy');
		await expect(later.getByTestId('vm-row')).toHaveCount(1);
	});
});
