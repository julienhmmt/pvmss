import { test, expect, type APIRequestContext, type Page } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

async function signInAdmin(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
	expect(response.status()).toBe(200);
}

async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', {
		data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
	});
	expect(response.status()).toBe(200);
}

// Finds the row whose first (name) cell matches `name` exactly, further
// scoped to rows containing `context` - e.g. distinguishing "local" from
// "local-lvm", or "local"@pve-node-01 from "local"@pve-node-02.
//
// The regex is matched against the cell's raw textContent, which carries the
// markup's surrounding whitespace (a cell renders as "local "), so the anchors
// have to tolerate it - otherwise nothing matches.
/** A template row, matched on its own name cell (the description shares the row's cells). */
function templateRow(page: Page, name: string) {
	const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	return page
		.locator('tr')
		.filter({ has: page.getByTestId('template-name').filter({ hasText: new RegExp(`^\\s*${escaped}\\s*$`) }) });
}

function exactRow(page: Page, name: string, context?: string) {
	const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	const row = page.locator('tr').filter({ has: page.locator('td', { hasText: new RegExp(`^\\s*${escaped}\\s*$`) }) });
	return context ? row.filter({ hasText: context }) : row;
}

async function forceEnglish(page: Page): Promise<void> {
	await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
}

test.describe('T11 admin catalog', () => {
	test.describe.configure({ mode: 'serial' });

	test.beforeEach(async ({ page }) => {
		await forceEnglish(page);
	});

	test('opens node details from the node list', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/nodes');
		const nodeLink = exactRow(page, 'pve-node-01').getByRole('link', { name: 'pve-node-01' });
		await expect(nodeLink).toHaveAttribute('href', '/admin/nodes/default/pve-node-01');
		await nodeLink.click();
		await expect(page).toHaveURL(/\/admin\/nodes\/default\/pve-node-01$/);
		await expect(page.getByTestId('admin-node-details')).toBeVisible();
		await page.getByRole('tab', { name: 'Hardware' }).click();
		await expect(page.locator('[data-testid="node-pci-disclosure"] summary')).toContainText('PCI hardware');
	});

	test('discovers and approves a node, storage, bridge, and ISO (US1, SC-001/002/007)', async ({ page }) => {
		await signInAdmin(page.request);

		// Nodes: pve-node-03 starts unapproved.
		await page.goto('/admin/nodes');
		const nodeRow = exactRow(page, 'pve-node-03');
		const nodeSwitch = nodeRow.getByRole('switch');
		await expect(nodeSwitch).toHaveAttribute('aria-checked', 'false');
		await nodeSwitch.click();
		await expect(nodeSwitch).toHaveAttribute('aria-checked', 'true');
		await page.reload();
		const nodeSwitchAfter = exactRow(page, 'pve-node-03').getByRole('switch');
		await expect(nodeSwitchAfter).toHaveAttribute('aria-checked', 'true');

		// Storages: local@pve-node-01 starts unapproved; local@pve-node-02 stays
		// approved and unaffected (FR-003 - per (name, node) pair, not by name).
		await page.goto('/admin/storages');
		const storageNode01 = exactRow(page, 'local', 'pve-node-01');
		const storageNode02 = exactRow(page, 'local', 'pve-node-02');
		await expect(storageNode01.getByRole('switch')).toHaveAttribute('aria-checked', 'false');
		await expect(storageNode02.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
		await storageNode01.getByRole('switch').click();
		await expect(storageNode01.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
		await expect(storageNode02.getByRole('switch')).toHaveAttribute('aria-checked', 'true');

		// Bridges: vmbr2 starts unapproved.
		await page.goto('/admin/bridges');
		// The name cell also carries the bridge type, so find the row by its switch.
		const bridgeRow = page.locator('tr').filter({ has: page.getByRole('switch', { name: /vmbr2 \(pve-node-02\)/ }) });
		const bridgeNode = await bridgeRow.locator('td').nth(1).textContent();
		const bridgeSwitch = bridgeRow.getByRole('switch');
		await expect(bridgeSwitch).toHaveAttribute('aria-checked', 'false');
		await bridgeSwitch.click();
		await expect(bridgeSwitch).toHaveAttribute('aria-checked', 'true');

		// ISOs: rocky-9 starts unapproved.
		await page.goto('/admin/isos');
		const isoRow = exactRow(page, 'rocky-9-generic-x86_64.iso');
		const isoSwitch = isoRow.getByRole('switch');
		await expect(isoSwitch).toHaveAttribute('aria-checked', 'false');
		await isoSwitch.click();
		await expect(isoSwitch).toHaveAttribute('aria-checked', 'true');

		// SC-002: the four approvals surface in T06's detailed create catalog
		// with zero changes to T06's own code. Switch to a non-admin user because
		// the create page is blocked for admins.
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Detailed/ }).click();
		// pve-node-03 is approved but has no approved storage or bridge, so the
		// catalog hides it (it could not host a VM); the bridge node stays offered.
		await expect(page.getByLabel('Node').locator('option[value="pve-node-03"]')).toHaveCount(0);
		await expect(page.getByLabel('Node').locator(`option[value="${bridgeNode ?? 'pve-node-01'}"]`)).toHaveCount(1);

		// Select the node that hosts the approved bridge; pve-node-01 is used
		// for the storage assertion and may differ from the bridge node.
		await page.getByLabel('Name').fill('web-e2e-catalog');
		await page.getByLabel('Node').selectOption(bridgeNode ?? 'pve-node-01');

		// ISOs are node-local (US1), so the dropdown stays empty until a node
		// is picked - this assertion has to come after the selection above.
		await expect(page.getByLabel('ISO').locator('option', { hasText: 'rocky-9-generic-x86_64.iso' })).toHaveCount(1);

		await page.getByRole('tab', { name: 'Disk' }).click();
		await expect(page.getByLabel('Storage').locator('option[value="local"]')).toHaveCount(1);
		// The stepper only advances once each step is complete, so the disk has
		// to be chosen before the network tab becomes reachable.
		await page.getByLabel('Storage').selectOption('local');

		await page.getByRole('tab', { name: 'Network' }).click();
		await expect(page.getByLabel('Bridge').locator('option[value="vmbr2"]')).toHaveCount(1);
	});

	test('disabling a node with running VMs opens a confirmation dialog (US1, SC-001)', async ({ page }) => {
		await signInAdmin(page.request);

		await page.goto('/admin/nodes');
		const nodeRow = exactRow(page, 'pve-node-01');
		const nodeSwitch = nodeRow.getByRole('switch');
		await expect(nodeSwitch).toHaveAttribute('aria-checked', 'true');

		await nodeSwitch.click();
		const dialog = page.getByRole('dialog');
		await expect(dialog).toBeVisible();
		await expect(dialog.getByRole('heading')).toContainText('Disable pve-node-01');
		await dialog.getByRole('button', { name: 'Disable' }).click();

		await expect(nodeSwitch).toHaveAttribute('aria-checked', 'false');
		await expect(dialog).toBeHidden();

		// Restore: every VM-creating and VM-editing spec relies on pve-node-01's
		// approved resources, so leaving the node disabled breaks them.
		const restore = await page.request.post('/api/v1/admin/nodes/toggle', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', name: 'pve-node-01', enabled: true }
		});
		expect(restore.status()).toBe(200);
	});

	test('creates, uses, disables, and re-enables a VM profile (US2, SC-005)', async ({ page }) => {
		await signInAdmin(page.request);

		await page.goto('/admin/profiles');
		// Two "New profile" buttons exist (toolbar + empty state).
		await page.getByRole('button', { name: 'New profile' }).first().click();
		await page.getByRole('textbox', { name: 'Label', exact: true }).fill('XLarge');
		await page.getByLabel('vCPU cores').fill('8');
		await page.getByLabel('Memory (MB)').fill('16384');
		await page.getByLabel('Disk (GB)').fill('160');
		await page.getByRole('button', { name: 'Create' }).click();

		const profileRow = page.locator('tr', { hasText: 'XLarge' });
		await expect(profileRow).toBeVisible();
		const profileSwitch = profileRow.getByRole('switch');
		await expect(profileSwitch).toHaveAttribute('aria-checked', 'true');

		// Appears in T06's simple-mode picker while enabled. The create page is
		// blocked for admins (vm/create.go: ErrAdminCannotCreate), so the picker
		// has to be checked as a pool-owning user.
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();
		await expect(page.getByRole('radio', { name: /XLarge/ })).toBeVisible();

		// Disabling removes it from the picker but keeps it listed (disabled) here.
		await signInAdmin(page.request);
		await page.goto('/admin/profiles');
		await profileRow.getByRole('switch').click();
		await expect(profileRow.getByRole('switch')).toHaveAttribute('aria-checked', 'false');

		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();
		await expect(page.getByRole('radio').first()).toBeVisible();
		await expect(page.getByRole('radio', { name: /XLarge/ })).toHaveCount(0);

		// Re-enabling restores it (FR-011: no cascade, nothing else to verify).
		await signInAdmin(page.request);
		await page.goto('/admin/profiles');
		await page.locator('tr', { hasText: 'XLarge' }).getByRole('switch').click();
		await expect(page.locator('tr', { hasText: 'XLarge' }).getByRole('switch')).toHaveAttribute(
			'aria-checked',
			'true'
		);
	});

	test('creates a tag, edits its color, and refuses to delete pvmss (US3, SC-006)', async ({ page }) => {
		await signInAdmin(page.request);

		await page.goto('/admin/tags');

		// pvmss is seeded in the System group; its drawer has no Delete control.
		await page.getByTestId('tags-group-system').getByRole('button', { name: 'Open tag pvmss' }).click();
		await expect(page.getByTestId('tag-protected-note')).toBeVisible();
		await expect(page.getByTestId('tag-danger-zone')).toHaveCount(0);
		await page.getByRole('button', { name: 'Cancel' }).click();
		const deletePvmss = await page.request.delete('/api/v1/admin/tags/pvmss?cluster=default', {
			headers: await csrfHeaders(page.request)
		});
		expect(deletePvmss.status()).toBe(403);

		// Create a tag in the drawer: VM count starts at 0.
		await page.getByRole('button', { name: 'New tag' }).first().click();
		await page.getByLabel(/Name/).fill('e2eteam');
		await page.getByRole('button', { name: 'Create' }).click();

		const card = page.getByRole('button', { name: 'Open tag e2eteam' });
		await expect(card).toBeVisible();
		await expect(card).toContainText('0');

		// Recolor with the hex field.
		await card.click();
		await page.getByLabel('Hex color').fill('#00ff00');
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(card).toContainText('#00ff00');

		// Delete it - succeeds, unlike pvmss, once the name is typed.
		await card.click();
		await page.getByLabel('Type e2eteam to confirm').fill('e2eteam');
		await page.getByTestId('tag-danger-zone').getByRole('button', { name: 'Delete e2eteam' }).click();
		await expect(page.getByRole('button', { name: 'Open tag e2eteam' })).toHaveCount(0);
	});

	test('approves a VM template from the admin page and a user sees it in the create wizard', async ({
		page
	}) => {
		await signInAdmin(page.request);

		await page.goto('/admin/templates');
		await expect(page.getByTestId('template-row')).toHaveCount(2);

		// No template is approved initially (the schema ships no demo rows).
		// Enable debian-12-cloud and verify the approval survives a reload.
		const debianSwitch = templateRow(page, 'debian-12-cloud').getByRole('switch');
		await expect(debianSwitch).toHaveAttribute('aria-checked', 'false');
		await debianSwitch.click();
		await expect(debianSwitch).toHaveAttribute('aria-checked', 'true');
		await page.reload();
		await expect(templateRow(page, 'debian-12-cloud').getByRole('switch')).toHaveAttribute('aria-checked', 'true');

		// SC: the approval surfaces in the user's create wizard.
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Detailed/ }).click();
		await page.getByLabel('Source').selectOption('template');
		await expect(page.getByLabel('Template').locator('option', { hasText: 'debian-12-cloud' })).toHaveCount(1);
	});

	test('a non-admin identity is redirected from the UI and rejected by the server (FR-008, SC-004)', async ({
		page
	}) => {
		const alice = await page.request.post('/api/v1/auth/login', {
			data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
		});
		expect(alice.status()).toBe(200);

		await page.goto('/admin/nodes');
		// Signed in without admin rights: sent home, not to the sign-in form.
		await expect(page).toHaveURL(/\/dashboard$/);

		const direct = await page.request.get('/api/v1/admin/nodes?cluster=default');
		expect(direct.status()).toBe(403);
	});
});
