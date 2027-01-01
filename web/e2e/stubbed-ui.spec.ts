import { expect, test } from '@playwright/test';
import { signInAlice } from './support/admin';

// UI only: the mock Proxmox has no SDN calls and no two weeks of metrics, so the
// server answers are stubbed. The server side is covered by the Go tests.
test.describe('Private network and size suggestion (stubbed API)', () => {
	test('a user reserves and releases their private network', async ({ page }) => {
		await signInAlice(page.request);
		let claimed = false;
		await page.route('**/api/v1/private-networks', async (route) => {
			const method = route.request().method();
			if (method === 'POST') claimed = true;
			if (method === 'DELETE') claimed = false;
			await route.fulfill({
				json: claimed ? { enabled: true, name: 'lab', subnet: '10.77.0.0/24' } : { enabled: true }
			});
		});
		await page.goto('/vms?cluster=default');
		await page.getByRole('textbox', { name: 'Name' }).fill('lab');
		await page.getByRole('button', { name: /reserve|claim|create/i }).click();
		await expect(page.getByText('10.77.0.0/24')).toBeVisible();
		await page.getByRole('button', { name: /release/i }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Confirm' }).click();
		await expect(page.getByRole('textbox', { name: 'Name' })).toBeVisible();
	});

	test('an under-used machine gets a smaller size suggestion', async ({ page }) => {
		await signInAlice(page.request);
		await page.route('**/api/v1/vms/default/*/sizing', (route) =>
			route.fulfill({ json: { cores: 2, currentCores: 4, cpu99: 0.5 } })
		);
		const list = (await (await page.request.get('/api/v1/vms?cluster=default')).json()) as {
			items: { vmid: number; status: string }[];
		};
		const running = list.items.find((item) => item.status === 'running');
		expect(running).toBeDefined();
		await page.goto(`/vms/default/${running!.vmid}`);
		await expect(page.getByTestId('vm-sizing')).toContainText('2');
	});
});
