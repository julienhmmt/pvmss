import { test, expect, type Page } from '@playwright/test';
import { signInAdmin } from './support/auth';
import { csrfHeaders } from './support/csrf';

// pvemock serves a single-node cluster with a Simple zone on 18008. The spec
// registers it for itself and removes it, so other specs never see it.
const cluster = 'private';

async function admin(page: Page, method: 'post' | 'delete', path: string, data?: object): Promise<void> {
	const response = await page.request[method](path, { headers: await csrfHeaders(page.request), data });
	expect(response.ok(), `${path}: ${await response.text()}`).toBe(true);
}

test.describe('Private networks', () => {
	test.beforeEach(async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
	});

	test.afterAll(async ({ browser }) => {
		const page = await browser.newPage();
		await signInAdmin(page.request);
		await page.request.delete(`/api/v1/admin/clusters/${cluster}`, { headers: await csrfHeaders(page.request) });
		await page.close();
	});

	test('an administrator enables the zone, then a pool reserves and releases a network', async ({ page }) => {
		await signInAdmin(page.request);
		await admin(page, 'post', '/api/v1/admin/clusters', {
			name: cluster, displayName: 'Private Demo', url: 'http://127.0.0.1:18008',
			tokenId: 'pvmss@pve!pvmss', tokenSecret: 'pvemock-token-secret'
		});
		await admin(page, 'post', '/api/v1/admin/recovery', { cluster, pools: ['pvmss-alice'] });
		await admin(page, 'post', '/api/v1/admin/nodes/toggle', { cluster, name: 'pve-node-01', enabled: true });
		await admin(page, 'post', '/api/v1/admin/bridges/toggle', { cluster, node: 'pve-node-01', name: 'vmbr0', enabled: true });

		await page.goto('/admin/bridges');
		await page.getByLabel('Cluster').selectOption(cluster);
		await page.getByLabel('Simple zone').fill('pvmss');
		await page.getByRole('button', { name: 'Enable private networks' }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Confirm' }).click();
		await expect(page.getByRole('button', { name: 'Disable new claims' })).toBeVisible();
		await expect(page.getByText('pnet1').first()).toBeVisible();

		const login = await page.request.post('/api/v1/auth/login', { data: { username: 'alice', password: 'pvmss-alice', cluster } });
		expect(login.status(), await login.text()).toBe(200);
		await page.goto('/vms');
		const section = page.getByRole('region', { name: 'Private networks' });
		await section.getByLabel('Name').fill('lab');
		await section.getByRole('button', { name: 'Reserve network' }).click();
		await expect(section.getByText(/lab/)).toBeVisible();
		await expect(section.getByRole('button', { name: 'Release network' })).toBeVisible();

		// The owner attaches the network to a machine as a second card, then detaches it.
		await page.goto(`/vms/${cluster}/100`);
		await page.getByRole('tab', { name: 'Network' }).click();
		await page.getByRole('button', { name: 'Attach private NIC' }).click();
		await expect(page.getByRole('button', { name: 'Detach private NIC' })).toBeVisible();
		await page.getByRole('button', { name: 'Detach private NIC' }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Detach private NIC' }).click();
		await expect(page.getByRole('button', { name: 'Attach private NIC' })).toBeVisible();

		await page.goto('/vms');
		await section.getByRole('button', { name: 'Release network' }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Confirm' }).click();
		await expect(section.getByRole('button', { name: 'Reserve network' })).toBeVisible();
	});
});
