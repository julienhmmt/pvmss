import { expect, test } from '@playwright/test';
import { signInAdmin, signInAlice } from './support/admin';
import { csrfHeaders } from './support/csrf';

const API = '/api/v1/admin/notifications/smtp';
const PASSWORD = 'e2e-smtp-password';

// No SMTP relay in the suite: delivery is covered by the Go tests. Here: the
// settings are saved, the password stays secret and a failed test is shown.
test.describe('Outgoing email', () => {
	test.afterAll(async ({ request }) => {
		await signInAdmin(request);
		const response = await request.put(API, {
			headers: await csrfHeaders(request),
			data: { enabled: false, host: 'smtp.invalid', port: 587, from: 'pvmss@example.org', admin: 'admin@example.org', username: '', password: '', allowPrivate: false }
		});
		expect(response.status(), await response.text()).toBe(200);
	});

	test('an administrator configures a relay and sees a failed test', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/settings?tab=notifications');
		await page.getByRole('button', { name: 'Configure' }).click();
		await page.getByRole('checkbox', { name: 'Send notifications' }).check();
		await page.getByRole('textbox', { name: 'SMTP server' }).fill('smtp.invalid');
		await page.getByRole('spinbutton', { name: /^Port/ }).fill('9');
		await page.getByRole('textbox', { name: 'Sender email' }).fill('pvmss@example.org');
		await page.getByRole('textbox', { name: /^Administrator email/ }).fill('admin@example.org');
		await page.getByRole('textbox', { name: /^Username/ }).fill('pvmss');
		await page.locator('input[type="password"]').fill(PASSWORD);
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByTestId('smtp-summary')).toContainText('smtp.invalid:9');
		expect(await (await page.request.get(API)).text()).not.toContain(PASSWORD);

		await page.getByRole('button', { name: 'Send a test' }).click();
		await expect(page.getByRole('alert')).toBeVisible();
	});

	test('a user records their email address in their profile', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/profile');
		const email = page.getByRole('textbox', { name: /Notification address/ });
		await email.fill('alice@example.org');
		await page.locator('form').filter({ has: email }).getByRole('button', { name: /save/i }).click();
		await expect.poll(async () => (await page.request.get('/api/v1/profile/email')).text()).toContain('alice@example.org');
		await page.reload();
		await expect(email).toHaveValue('alice@example.org');
		await email.fill('');
		await page.locator('form').filter({ has: email }).getByRole('button', { name: /save/i }).click();
	});
});
