import { test, expect } from '@playwright/test';
import { setPolicy, signInAdmin, signInAlice } from './support/auth';
import { csrfHeaders } from './support/csrf';
import { cleanupCreatedVms, createVm } from './support/vms';

// The expiry itself (stop, grace period, deletion) needs days to pass and is
// covered by the Go tests (internal/vm/lease_*_test.go). This covers what the
// owner sees and does before that.
test.describe('Machine leases', () => {
	test.beforeAll(async ({ playwright, baseURL }) => {
		const request = await playwright.request.newContext({ baseURL: baseURL! });
		await setPolicy(request, { gabarit: { leaseDays: 1, leaseWarningDays: 7, leaseGraceDays: 7 } });
		await request.dispose();
	});

	test.afterAll(async ({ playwright, baseURL }) => {
		const request = await playwright.request.newContext({ baseURL: baseURL! });
		await signInAlice(request);
		await cleanupCreatedVms(request);
		await setPolicy(request, { gabarit: { leaseDays: 0 } });
		await request.dispose();
	});

	test('the creation form says when the machine will expire', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();

		await expect(page.getByText(/The new machine expires on .* after a grace period of 7 day/)).toBeVisible();
	});

	test('the owner is warned on the list, dashboard and machine page, and can extend', async ({ page }) => {
		await signInAlice(page.request);
		const vm = await createVm(page.request, 'lease-e2e-warn');

		await page.goto('/vms?cluster=default&search=lease-e2e-warn');
		await expect(page.getByTestId('lease-notice').first()).toBeVisible();

		await page.goto('/dashboard');
		await expect(page.getByTestId('lease-notice').first()).toBeVisible();

		await page.goto(`/vms/default/${vm.vmid}`);
		const notice = page.getByTestId('lease-notice');
		await expect(notice).toContainText('This machine expires on');
		await notice.getByTestId('lease-extend').click();
		await expect(page.getByText('Lease of "lease-e2e-warn" extended until')).toBeVisible();
	});

	test('an administrator can remove a lease; the owner cannot', async ({ page }) => {
		await signInAlice(page.request);
		const vm = await createVm(page.request, 'lease-e2e-remove');
		const path = `/api/v1/vms/default/${vm.vmid}/lease`;

		const refused = await page.request.delete(path, { headers: await csrfHeaders(page.request) });
		expect(refused.status()).toBe(403);

		await signInAdmin(page.request);
		const removed = await page.request.delete(path, { headers: await csrfHeaders(page.request) });
		expect(removed.ok(), await removed.text()).toBe(true);

		await signInAlice(page.request);
		await page.goto(`/vms/default/${vm.vmid}`);
		await expect(page.getByRole('heading', { name: 'lease-e2e-remove' })).toBeVisible();
		await expect(page.getByTestId('lease-notice')).toHaveCount(0);
	});
});
