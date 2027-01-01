import { expect, test } from '@playwright/test';
import { approveHosting, savePolicy, signInAdmin, signInAlice } from './support/admin';
import { cleanupCreatedVms, createVm, deleteVmsByPrefix, type CreatedVm } from './support/vms';

// The expiry sweep runs once a day, so stop and deletion are covered by the Go
// tests. Here: what the owner and the administrator see and can do before that.
test.describe('VM leases', () => {
	test.describe.configure({ mode: 'serial' });

	const name = 'web-e2e-lease';
	let vm: CreatedVm;

	test.beforeAll(async ({ request }) => {
		await signInAdmin(request);
		await approveHosting(request);
		await savePolicy(request, { gabarit: { leaseDays: 5, leaseWarningDays: 2, leaseGraceDays: 7 } });
		await signInAlice(request);
		vm = await createVm(request, name);
		// The machine keeps its 5 days; a longer lease and warning put it in "soon".
		await signInAdmin(request);
		await savePolicy(request, { gabarit: { leaseDays: 60, leaseWarningDays: 20 } });
	});

	test.afterAll(async ({ request }) => {
		await signInAlice(request);
		await deleteVmsByPrefix(request, name);
		await cleanupCreatedVms(request);
		await signInAdmin(request);
		await savePolicy(request, { gabarit: { leaseDays: 0, leaseWarningDays: 7, leaseGraceDays: 7 } });
	});

	test('the creation form and Duplicate announce the expiry, and the copy reaches the bell', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /^Recommended Simple/ }).click();
		await expect(page.getByTestId('new-lease-hint')).toBeVisible();

		await page.goto(`/vms/default/${vm.vmid}`);
		await page.getByTestId('vm-action-menu').click();
		await page.getByTestId('vm-menu-clone').click();
		await expect(page.getByRole('dialog').getByTestId('new-lease-hint')).toBeVisible();
		await page.getByTestId('clone-name').fill(`${name}-copy`);
		await page.getByTestId('clone-confirm').click();
		await expect
			.poll(async () => {
				const list = (await (await page.request.get('/api/v1/vm-creations')).json()) as {
					items: { name: string; status: string }[];
				};
				return list.items.find((item) => item.name === `${name}-copy`)?.status;
			})
			.toBe('done');
		await page.reload();
		await page.getByTestId('notification-bell').click();
		await expect(page.getByRole('menuitem', { name: new RegExp(`${name}-copy`) })).toBeVisible();
	});

	test('the administrator sees the machine among those about to expire', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/vms?cluster=default&lease=expiring&sortBy=expiry');
		await expect(page.getByText(name, { exact: true }).first()).toBeVisible();
	});

	test('the owner is warned everywhere and extends the lease', async ({ page }) => {
		await signInAlice(page.request);

		await page.goto('/');
		await expect(page.getByTestId('dashboard-leases')).toContainText(name);
		await page.getByTestId('notification-bell').click();
		await expect(page.getByRole('menuitem', { name: new RegExp(name) }).first()).toBeVisible();

		await page.goto('/vms?cluster=default');
		await expect(page.getByRole('button', { name: `Extend the lease of ${name}` })).toBeVisible();

		await page.goto(`/vms/default/${vm.vmid}`);
		const banner = page.getByTestId('vm-lease-banner');
		await expect(banner).toContainText('This machine expires on');
		await banner.getByTestId('lease-extend').click();
		await expect(page.getByText(`Lease of "${name}" extended until`)).toBeVisible();
		await expect(banner).toBeHidden();

		await page.reload();
		await expect(page.getByTestId('vm-lease')).toBeVisible();
		await expect(banner).toBeHidden();
	});
});
