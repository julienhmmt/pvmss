import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

const ANNOUNCEMENTS = '/api/v1/admin/announcements';

async function newPage(browser: Browser, contexts: BrowserContext[]): Promise<Page> {
	const context = await browser.newContext();
	contexts.push(context);
	return context.newPage();
}

async function signInUser(page: Page): Promise<void> {
	await page.goto('/login');
	await page.locator('#login-cluster').selectOption('default');
	await page.locator('input[autocomplete="username"]').fill('alice');
	await page.locator('input[autocomplete="current-password"]').fill('pvmss-alice');
	await page.locator('button[type="submit"]').click();
}

test.describe('Announcements and maintenance mode', () => {
	test.describe.configure({ mode: 'serial' });

	const contexts: BrowserContext[] = [];

	test.beforeEach(async ({ page }) => {
		const login = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(login.status()).toBe(200);
	});

	// A maintenance left on would block every later spec.
	test.afterEach(async ({ page }) => {
		const { announcements } = (await (await page.request.get(ANNOUNCEMENTS)).json()) as { announcements: { id: number }[] };
		for (const { id } of announcements) {
			await page.request.delete(`${ANNOUNCEMENTS}/${id}`, { headers: await csrfHeaders(page.request) });
		}
		await Promise.all(contexts.splice(0).map((context) => context.close()));
	});

	test('an administrator publishes a banner that a visitor can dismiss', async ({ page, browser }) => {
		await page.goto('/admin/announcements');
		await page.getByRole('button', { name: 'New announcement' }).click();
		await page.getByRole('textbox', { name: 'Message' }).fill('Storage work on Friday');
		await page.getByLabel('Also show on public pages').check();
		await page.getByLabel('Users can dismiss it').check();
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByTestId('announcement')).toContainText('Storage work on Friday');

		const visitor = await newPage(browser, contexts);
		await visitor.goto('/login');
		await expect(visitor.getByTestId('announcement')).toContainText('Storage work on Friday');
		await visitor.getByRole('button', { name: 'Dismiss this announcement' }).click();
		await visitor.reload();
		await expect(visitor.locator('#user-login-form')).toBeVisible();
		await expect(visitor.getByTestId('announcement')).toHaveCount(0);
	});

	test('dates are picked on a calendar and a clock', async ({ page }) => {
		await page.goto('/admin/announcements');
		await page.getByRole('button', { name: 'New announcement' }).click();
		await page.getByRole('textbox', { name: 'Message' }).fill('Planned work');
		await page.getByRole('button', { name: 'Choose date and time: Start' }).click();
		const picker = page.getByRole('dialog', { name: 'Start' });
		await picker.getByRole('button', { name: 'Next month' }).click();
		await picker.getByRole('gridcell').getByText('15', { exact: true }).click();
		await picker.getByRole('button', { name: 'Hour 20' }).last().click();
		await picker.getByRole('button', { name: 'Minute 30' }).last().click();
		await expect(page.getByRole('textbox', { name: 'Start' })).toHaveValue(/^\d{2}\/15\/\d{4}, 20:30$/);

		// Escape closes the picker, not the form behind it.
		await page.keyboard.press('Escape');
		await expect(picker).toHaveCount(0);
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByRole('row', { name: /Planned work/ })).toContainText('Scheduled');
	});

	test('a maintenance locks users out, keeps administrators in, and ends', async ({ page, browser }) => {
		const user = await newPage(browser, contexts);
		await signInUser(user);
		await expect(user).toHaveURL(/\/dashboard$/);

		await page.goto('/admin/announcements');
		await page.getByRole('button', { name: 'New announcement' }).click();
		await page.getByRole('textbox', { name: 'Message' }).fill('Upgrading Proxmox');
		await page.getByTestId('announcement-blocks').check();
		await page.getByRole('button', { name: 'Save' }).click();
		await page.getByRole('button', { name: 'Start maintenance' }).click();
		await expect(page.getByTestId('maintenance-banner')).toContainText('users are blocked');

		// The open tab is told by its next request, or by the 30 s poll.
		await user.getByRole('link', { name: 'My machines' }).first().click();
		await expect(user.getByTestId('maintenance-screen')).toContainText('Upgrading Proxmox');
		expect((await user.request.get('/api/v1/vms')).status()).toBe(503);
		expect((await user.request.get('/health')).status()).toBe(200);

		await signInUser(user);
		await expect(user.locator('#login-error')).toContainText('Only administrators can sign in');

		// Every other page of a signed-out browser shows the maintenance too.
		await user.goto('/vms');
		await expect(user.getByTestId('maintenance-screen')).toBeVisible();

		await page.reload();
		await page.getByRole('button', { name: 'Turn off: Upgrading Proxmox' }).click();
		await expect(page.getByTestId('maintenance-banner')).toHaveCount(0);

		// The page notices by itself: returning to the tab polls at once, without the 30 s wait.
		await user.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
		await expect(user.getByTestId('maintenance-screen')).toHaveCount(0);
		await signInUser(user);
		await expect(user).toHaveURL(/\/(dashboard|vms)$/);
	});

	test('an administrator can sign in during a maintenance', async ({ page, browser }) => {
		const created = await page.request.post(ANNOUNCEMENTS, {
			headers: await csrfHeaders(page.request),
			data: { message: 'Closed', severity: 'warning', enabled: true, blocksAccess: true }
		});
		expect(created.status()).toBe(201);

		const admin = await newPage(browser, contexts);
		await admin.goto('/');
		await admin.getByRole('link', { name: 'Administrator sign-in' }).click();
		await admin.getByTestId('admin-login-link').click();
		await expect(admin.getByTestId('admin-login-screen')).toBeVisible();
		await admin.locator('input[autocomplete="current-password"]').fill('pvmss-e2e-admin');
		await admin.locator('button[type="submit"]').click();
		await expect(admin).toHaveURL(/\/admin$/);
		await expect(admin.getByTestId('maintenance-banner')).toBeVisible();
	});
});
