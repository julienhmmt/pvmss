import { test, expect, type Page } from '@playwright/test';

// Tabs write ?tab= without a navigation; Back and Forward must show the panel the URL names.
async function expectTab(page: Page, id: string, url: RegExp): Promise<void> {
	await expect(page).toHaveURL(url);
	await expect(page.locator(`#tab-${id}`)).toHaveAttribute('aria-selected', 'true');
	await expect(page.locator(`#panel-${id}`)).toBeVisible();
}

test.describe('tabs and browser history', () => {
	test.beforeEach(async ({ page }) => {
		const response = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(response.status()).toBe(200);
	});

	test('Back and Forward follow the tabs of a cluster', async ({ page }) => {
		await page.goto('/admin/clusters/default');
		await page.locator('#tab-infrastructure').click();
		await expectTab(page, 'infrastructure', /\?tab=infrastructure$/);
		await page.locator('#tab-connection').click();
		await expectTab(page, 'connection', /\?tab=connection$/);

		await page.goBack();
		await expectTab(page, 'infrastructure', /\?tab=infrastructure$/);
		await page.goBack();
		await expectTab(page, 'status', /\/admin\/clusters\/default$/);
		await page.goForward();
		await expectTab(page, 'infrastructure', /\?tab=infrastructure$/);
	});

	test('Back from another page restores the tab', async ({ page }) => {
		await page.goto('/admin/nodes/default/pve-node-01');
		await page.locator('#tab-workloads').click();
		await expectTab(page, 'workloads', /\?tab=workloads$/);
		await page.locator('a[href="/admin/bridges"]').first().click();
		await expect(page).toHaveURL(/\/admin\/bridges$/);

		await page.goBack();
		await expectTab(page, 'workloads', /\?tab=workloads$/);
	});

	test('a deep link to the create dialog cleans its URL', async ({ page }) => {
		await page.goto('/admin/pools?create=1');
		await expect(page.locator('dialog[open]')).toBeVisible();
		await expect(page).toHaveURL(/\/admin\/pools$/);
	});

	test('Back to the pools page does not reopen the create dialog', async ({ page }) => {
		// In-app link, so the URL write meets a navigation that is still running.
		await page.goto('/admin');
		await page.getByTestId('dashboard-create-user').click();
		await expect(page.locator('dialog[open]')).toBeVisible();
		await expect(page).toHaveURL(/\/admin\/pools$/);
		await page.keyboard.press('Escape');
		await expect(page.locator('dialog[open]')).toHaveCount(0);
		await page.locator('a[href="/search"]').first().click();
		await expect(page).toHaveURL(/\/search$/);

		await page.goBack();
		await expect(page).toHaveURL(/\/admin\/pools$/);
		await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
		await expect(page.locator('dialog[open]')).toHaveCount(0);
	});

	test('an expired session keeps the tab for the next sign-in', async ({ page }) => {
		await page.goto('/admin/clusters/default');
		await page.locator('#tab-infrastructure').click();
		await expectTab(page, 'infrastructure', /\?tab=infrastructure$/);

		// The API client sends this event on any 401.
		await page.evaluate(() => globalThis.dispatchEvent(new Event('pvmss-unauthorized')));
		await expect(page).toHaveURL(/\?next=.*tab%3Dinfrastructure$/);
	});
});
