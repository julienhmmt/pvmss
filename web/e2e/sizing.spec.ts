import { test, expect } from '@playwright/test';
import { signInAlice } from './support/auth';

// The mock keeps dev-01 (123) idle for a month; the other guests are busy.
test.describe('Smaller size suggestion', () => {
	test('is shown under the graphs of an idle machine only', async ({ page }) => {
		await signInAlice(page.request);

		await page.goto('/vms/default/123');
		await expect(page.getByTestId('vm-sizing')).toContainText('1');
		await expect(page.getByTestId('vm-sizing')).toContainText('GB');

		await page.goto('/vms/default/100');
		await expect(page.getByTestId('vm-metrics-row')).toBeVisible();
		await expect(page.getByTestId('vm-sizing')).toHaveCount(0);
	});
});
