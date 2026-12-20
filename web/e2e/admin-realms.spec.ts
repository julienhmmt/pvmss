import { test, expect } from '@playwright/test';
import { enableRealm } from './support/realms';

test('a realm switch stays on its cluster', async ({ page }) => {
	await enableRealm(page.request, 'secondary', 'staff');
	await page.goto('/admin/clusters/secondary?tab=realms');
	const staff = page.getByTestId('realm-staff');
	await expect(staff).toContainText('Enabled');
	await expect(page.getByTestId('realm-pve').getByRole('button')).toHaveCount(0);

	await staff.getByRole('button', { name: 'Disable' }).click();
	await expect(page.getByRole('dialog')).toContainText('VMs stay unchanged');
	await page.getByRole('button', { name: 'Cancel' }).click();
	await expect(staff).toContainText('Enabled');

	await staff.getByRole('button', { name: 'Disable' }).click();
	await page.getByTestId('realm-confirm').click();
	await expect(staff).toContainText('Disabled');

	// The other cluster never saw the switch.
	await page.goto('/admin/clusters/default?tab=realms');
	await expect(page.getByTestId('realm-staff')).toContainText('Disabled');
	await page.getByTestId('realm-staff').getByRole('button', { name: 'Enable' }).click();
	await expect(page.getByTestId('realm-staff')).toContainText('Enabled');
	await page.goto('/admin/clusters/secondary?tab=realms');
	await expect(page.getByTestId('realm-staff')).toContainText('Disabled');
});
