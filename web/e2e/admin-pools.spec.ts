import { expect, test } from '@playwright/test';
import { enableRealm } from './support/realms';

test.describe('PVMSS user administration', () => {
	test.describe.configure({ mode: 'serial' });

	test('creates, searches, and deletes a PVMSS user as an admin', async ({ page }) => {
		const login = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(login.status()).toBe(200);

		await page.goto('/admin/pools');
		await expect(page.getByRole('heading', { name: 'PVMSS users' })).toBeVisible();
		await page.getByRole('button', { name: 'Create PVMSS user' }).first().click();
		await page.getByLabel('User name').fill('e2eteam');
		// No password field: PVMSS generates the sign-in credentials and shows them once.
		await page.getByRole('button', { name: 'Create user' }).click();
		await expect(page.getByRole('row', { name: /pvmss-e2eteam@pve/ })).toBeVisible();
		await expect(page.getByText('PVMSS user created')).toBeVisible();

		const dismissCredentials = page.getByRole('button', { name: /shared these credentials/i });
		if (await dismissCredentials.isVisible().catch(() => false)) {
			await dismissCredentials.click();
		}

		await page.getByLabel('Search PVMSS users').fill('E2E');
		await expect(page.getByRole('row', { name: /pvmss-e2eteam@pve/ })).toBeVisible();
		await expect(page.getByRole('row', { name: /alice/ })).toHaveCount(0);

		const userRow = page.getByRole('row', { name: /pvmss-e2eteam@pve/ });
		await userRow.getByRole('button', { name: 'Delete user “pvmss-e2eteam”' }).click();
		const deleteDialog = page.getByRole('dialog', { name: 'Delete user “e2eteam”?' });
		await expect(deleteDialog).toBeVisible();
		await deleteDialog.getByLabel('Type e2eteam to confirm').fill('e2eteam');
		// The confirm names the account it will delete, not a bare "Delete user".
		await deleteDialog.getByRole('button', { name: 'Delete user “e2eteam”' }).click();
		await expect(page.getByRole('row', { name: /pvmss-e2eteam@pve/ })).toHaveCount(0);
		await expect(page.getByTestId('toast').filter({ hasText: /PVMSS user .*e2eteam deleted/ })).toBeVisible();
	});
});

test('grants a realm user access without issuing credentials', async ({ page }) => {
	const login = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(login.status()).toBe(200);
	await enableRealm(page.request, 'default', 'corp');
	await page.goto('/admin/pools');
	await page.getByRole('button', { name: 'Grant access' }).click();
	await page.getByLabel('Proxmox realm').selectOption('corp');
	await page.getByLabel('The user is not in the list: type their name').check();
	await page.getByLabel('External user name').fill('sam');
	await page.getByRole('dialog').getByRole('button', { name: 'Grant access' }).click();
	await expect(page.getByRole('link', { name: 'sam@corp' })).toBeVisible();
	await expect(page.getByText('Initial password')).toHaveCount(0);
	await page.reload();
	await page.getByRole('link', { name: 'sam@corp' }).click();
	await expect(page.getByText('sam@corp', { exact: true }).first()).toBeVisible();
	await expect(page.getByRole('button', { name: /reset password/i })).toHaveCount(0);
});
