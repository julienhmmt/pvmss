import { test, expect } from '@playwright/test';
import { signInAdmin } from './support/auth';

test('the bridge catalog lists Open vSwitch bridges and SDN VNets', async ({ page }) => {
	await signInAdmin(page.request);
	await page.goto('/admin/bridges');

	await expect(page.getByRole('row').filter({ hasText: 'ovs0' })).toContainText('OVS bridge');
	await expect(page.getByRole('row').filter({ hasText: 'labnet' })).toContainText('SDN VNet');

	const toggle = page.getByRole('switch', { name: /labnet \(pve-node-01\)/ });
	await toggle.click();
	await expect(toggle).toHaveAttribute('aria-checked', 'true');
	await toggle.click();
	await expect(toggle).toHaveAttribute('aria-checked', 'false');
});
