import { expect, test, type Page } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

interface Credentials {
	name: string;
	username: string;
	password: string;
}

async function signIn(page: Page, username: string, password: string): Promise<void> {
	await page.goto('/login');
	await page.locator('input[autocomplete="username"]').fill(username);
	await page.locator('input[autocomplete="current-password"]').fill(password);
	await page.locator('#login-cluster').selectOption('default');
	await page.locator('button[type="submit"]').click();
}

test.describe('Disabling a PVMSS user', () => {
	test.describe.configure({ mode: 'serial' });

	test('blocks sign-in with an account-disabled page until an admin enables the user again', async ({ page, browser }) => {
		// The user is created for this spec: disabling a shared fixture account would break later specs.
		const login = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(login.status()).toBe(200);
		const created = await page.request.post('/api/v1/admin/pools?cluster=default', {
			headers: await csrfHeaders(page.request),
			data: { name: 'e2eblock' }
		});
		expect(created.status()).toBe(201);
		const user = (await created.json()) as Credentials;

		const userContext = await browser.newContext();
		const userPage = await userContext.newPage();

		try {
			// Disable from the admin UI.
			await page.goto(`/admin/pools/${encodeURIComponent(user.name)}?cluster=default`);
			await page.getByTestId('pool-toggle-disabled-open').click();
			const disableDialog = page.getByRole('dialog', { name: `Disable ${user.name}@pve?` });
			await expect(disableDialog).toBeVisible();
			await disableDialog.getByRole('button', { name: 'Disable user' }).click();
			await expect(disableDialog).toBeHidden();
			await expect(page.getByText('Disabled', { exact: true })).toBeVisible();

			// Right credentials, but no session: the user lands on the disabled page.
			await signIn(userPage, user.username, user.password);
			await expect(userPage).toHaveURL(/\/account-disabled$/);
			await expect(userPage.getByRole('heading', { name: 'Your account is disabled' })).toBeVisible();
			expect((await userPage.request.get('/api/v1/auth/me')).status()).toBe(401);

			// Wrong password stays a plain credentials error: the block is not revealed.
			const wrong = await userPage.request.post('/api/v1/auth/login', {
				data: { username: user.username, password: 'not-the-password', cluster: 'default', realm: 'pve' }
			});
			expect(wrong.status()).toBe(401);

			// Enable again from the admin UI: the same credentials now sign in.
			await page.getByTestId('pool-toggle-disabled-open').click();
			const enableDialog = page.getByRole('dialog', { name: `Enable ${user.name}@pve?` });
			await enableDialog.getByRole('button', { name: 'Enable user' }).click();
			await expect(enableDialog).toBeHidden();

			await signIn(userPage, user.username, user.password);
			await expect(userPage).toHaveURL(/\/dashboard$/);
		} finally {
			await userContext.close();
			await page.request.delete(`/api/v1/admin/pools/${encodeURIComponent(user.name)}?cluster=default`, {
				headers: await csrfHeaders(page.request)
			});
		}
	});
});
