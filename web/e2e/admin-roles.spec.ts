import { expect, test } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

test('operators support existing machines and lose access when reassigned to auditor', async ({ request, page, browser }) => {
	const username = 'staff-' + Date.now();
	const password = 'local-test-account';
	const login = '/api/v1/auth/admin-login';
	const accounts = '/api/v1/admin/accounts';
	const owner = await request.post(login, { data: { password: 'pvmss-e2e-admin' } });
	expect(owner.ok()).toBe(true);
	const headers = await csrfHeaders(request);
	const created = await request.post(accounts, { headers, data: { username, password, role: 'operator' } });
	expect(created.status()).toBe(201);
	const account = await created.json() as { id: number };
	const staff = await browser.newPage();
	const denied: string[] = [];
	staff.on('response', (response) => {
		if (response.status() === 403) denied.push(new URL(response.url()).pathname);
	});
	try {
		const signIn = async () => {
			const result = await staff.request.post(login, { data: { username, password } });
			expect(result.status()).toBe(200);
			return (await result.json() as { role: string }).role;
		};
		expect(await signIn()).toBe('operator');
		await staff.goto('/admin/settings');
		await expect(staff).toHaveURL(/\/admin\/vms$/);
		await expect(staff.getByTestId('admin-vm-row').first()).toBeVisible();
		await expect(staff.locator('a[href="/admin/settings"]')).toHaveCount(0);
		await expect(staff.locator('a[href="/admin/quota-requests"]').first()).toBeVisible();
		await expect(staff.locator('[data-testid="admin-vm-console"], [data-testid="admin-vm-start"]').first()).toBeVisible();

		await staff.getByTestId('admin-vm-row-link').first().click();
		await staff.getByTestId('vm-action-menu').click();
		await expect(staff.getByTestId('vm-menu-migrate')).toBeVisible();
		await expect(staff.getByTestId('vm-menu-delete')).toHaveCount(0);
		await expect(staff.getByTestId('vm-menu-clone')).toHaveCount(0);
		await staff.goto('/admin/quota-requests');
		await expect(staff.getByRole('heading', { level: 1 })).toBeVisible();

		// Operators see a template's details and edit it, but never delete it.
		await staff.goto('/admin/templates');
		await expect(staff.getByTestId('template-row').first()).toBeVisible();
		await expect(staff.getByTestId('template-more')).toHaveCount(0);
		await expect(staff.getByRole('switch')).toHaveCount(0);
		const template = staff.getByTestId('template-row').filter({ hasText: '9001' });
		await template.getByTestId('template-details-toggle').click();
		await expect(staff.getByTestId('template-details')).toBeVisible();
		await template.getByTestId('template-edit').click();
		await staff.locator('#template-edit-9001').getByLabel('Description').fill('Edited by support');
		await staff.getByTestId('template-save').click();
		await expect(template.getByTestId('template-description')).toHaveText('Edited by support');

		await page.context().addCookies((await request.storageState()).cookies);
		await page.goto('/admin/settings?tab=accounts');
		const row = page.getByRole('row').filter({ hasText: username });
		await row.getByRole('button', { name: /role/i }).click();
		await page.locator('select[name="account-role"]').selectOption('auditor');
		await page.getByTestId('account-role-save').click();
		await expect(row).toContainText('Auditor');
		expect((await staff.request.get('/api/v1/auth/me')).status()).toBe(401);

		expect(await signIn()).toBe('auditor');
		await staff.goto('/vms/default/100/console');
		await expect(staff).toHaveURL(/\/admin\/vms$/);
		await expect(staff.getByTestId('admin-vm-row').first()).toBeVisible();
		await expect(staff.locator('[data-testid="admin-vm-console"], [data-testid="admin-vm-start"]')).toHaveCount(0);
		await staff.getByTestId('admin-vm-row-link').first().click();
		await expect(staff.getByTestId('vm-detail-header')).toBeVisible();
		await expect(staff.getByTestId('vm-action-menu')).toHaveCount(0);
		await expect(staff.getByTestId('vm-console-open')).toHaveCount(0);
		await staff.goto('/admin');
		await expect(staff.getByTestId('dashboard-refreshed-at')).toBeVisible();
		await expect(staff.getByTestId('dashboard-create-user')).toHaveCount(0);
		await staff.goto('/admin/templates');
		await expect(staff.getByTestId('template-row').first()).toBeVisible();
		await expect(staff.locator('[data-testid="template-details-toggle"], [data-testid="template-edit"], [data-testid="template-more"]')).toHaveCount(0);
		await staff.goto('/admin/settings?tab=database');
		await expect(staff.locator('#panel-audit')).toBeVisible();
		await expect(staff.locator('#tab-accounts, #tab-database, #tab-logging')).toHaveCount(0);
		expect(denied).toEqual([]);
		expect((await staff.request.get('/api/v1/admin/audit/export')).status()).toBe(200);
		expect((await staff.request.get('/api/v1/admin/db/export')).status()).toBe(403);
	} finally {
		await staff.close();
		await request.delete(accounts + '/' + account.id, { headers });
	}
});
