import { test, expect, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', {
		data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
	});
	expect(response.status()).toBe(200);
}

/** Waits until the server has finished every step of a clone. */
async function expectCreationDone(request: APIRequestContext, id: number): Promise<void> {
	await expect
		.poll(async () => {
			const list = (await (await request.get('/api/v1/vm-creations')).json()) as { items: { id: number; status: string; warnings: string[] }[] };
			const creation = list.items.find((item) => item.id === id);
			return creation && { status: creation.status, warnings: creation.warnings };
		})
		.toEqual({ status: 'done', warnings: [] });
}

// The Playwright server process holds the mock dataset in memory across test
// files, so VMs created here must be deleted again - T04's list specs assert
// exact row counts. The registry is per worker and per test: a blanket
// prefix sweep raced under fullyParallel, where a finished test's afterEach
// deleted a sibling's in-flight VM before its list assertion.
const submittedNames: string[] = [];

async function deleteCreatedVms(request: APIRequestContext): Promise<void> {
	if (submittedNames.length === 0) return;
	// cluster is required: the all-clusters path (empty cluster) fails
	// server-side, which silently skipped this cleanup.
	const list = await request.get('/api/v1/vms?cluster=default&pageSize=100');
	if (!list.ok()) return;
	const vms = (await list.json()) as { items: { vmid: number; name: string }[] };
	for (const name of submittedNames.splice(0)) {
		const vm = vms.items.find((item) => item.name === name);
		if (vm === undefined) continue;
		// force=true: these VMs are created running, and a plain delete is
		// refused with 409 for a running VM, which left them behind.
		await request.delete(`/api/v1/vms/default/${vm.vmid}?force=true`, { headers: await csrfHeaders(request) });
	}
}

test.describe('T06 VM creation', () => {
	test.afterEach(async ({ page }) => {
		// Re-authenticate as alice: the last test in this file signs in as
		// admin, who cannot delete a pool-owned VM.
		await signInAlice(page.request);
		await deleteCreatedVms(page.request);
	});
	test('a visit opens on the mode chooser, and Simple enters the guided form', async ({
		page
	}) => {
		await page.addInitScript(() => {
			localStorage.setItem('pvmss-locale', 'en');
			// A mode saved by an older version must not skip the chooser.
			localStorage.setItem('pvmss-create-mode', 'detailed');
		});
		await signInAlice(page.request);
		await page.goto('/vms/create');

		// The chooser asks the question; neither wizard is rendered yet.
		await expect(page.getByRole('heading', { name: 'Create a machine' })).toBeVisible();
		await expect(page.getByText('Creation mode')).toBeVisible();
		await expect(page.getByRole('button', { name: /Simple/ })).toBeVisible();
		await expect(page.getByRole('button', { name: /Detailed/ })).toBeVisible();
		await expect(page.getByLabel('Name')).toHaveCount(0);

		await page.getByRole('button', { name: /Simple/ }).click();
		await expect(page.getByLabel('Name')).toBeVisible();
		// The old mode tab row is gone - Detailed is only reachable via the chooser.
		await expect(page.getByRole('tab', { name: 'Detailed' })).toHaveCount(0);
	});

	test('change mode returns to the chooser with the entered values kept', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms/create');

		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByLabel('Name').fill('web-e2e-change');

		await page.getByTestId('vm-create-change-mode').click();
		// Back on the chooser: the cards are there and the form is gone.
		await expect(page.getByRole('button', { name: /Detailed/ })).toBeVisible();
		await expect(page.getByLabel('Name')).toHaveCount(0);

		// Re-entering the same mode keeps what was typed.
		await page.getByRole('button', { name: /Simple/ }).click();
		await expect(page.getByLabel('Name')).toHaveValue('web-e2e-change');
	});

	test('detailed mode: the step row reads as a stepper and moves', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Detailed/ }).click();

		const base = page.getByRole('tab', { name: 'Base' });
		await expect(base).toHaveAttribute('aria-current', 'step');

		// A later step cannot be reached (and must not be ticked) while Base is
		// incomplete: the click lands back on Base with its errors revealed.
		await page.getByRole('tab', { name: 'Disk' }).click();
		await expect(base).toHaveAttribute('aria-current', 'step');
		await expect(page.getByText('Name is required.')).toBeVisible();
		// No completion tick: the step was never valid.
		await expect(base.locator('svg')).toHaveCount(0);
		await expect(page.getByRole('tab', { name: 'Disk' }).locator('svg')).toHaveCount(0);

		await page.getByLabel('Name').fill('web-e2e-stepper');
		await page.getByLabel('Node').selectOption('pve-node-02');

		await page.getByRole('tab', { name: 'Disk' }).click();
		await expect(page.getByRole('tab', { name: 'Disk' })).toHaveAttribute('aria-current', 'step');
		await expect(base).not.toHaveAttribute('aria-current', 'step');
		// Base is complete now, so it earns its tick.
		await expect(base.locator('svg')).toHaveCount(1);
	});

	test('simple mode: create a VM and watch it appear in the list', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms?cluster=default');

		await page.getByRole('link', { name: 'Create a machine' }).click();
		await expect(page).toHaveURL(/\/vms\/create/);

		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByRole('radio', { name: /Medium/ }).check();
		await page.getByLabel('Name').fill('web-e2e-01');
		submittedNames.push('web-e2e-01');
		await page.getByRole('button', { name: 'Create this machine' }).click();

		await expect(page).toHaveURL(/\/vms$/);

		// The navbar task tray was replaced by the Activity badge + Toaster in
		// the Layer B shell, so the completion signal is the toast.
		await expect(page.getByText('VM "web-e2e-01" created')).toBeVisible({ timeout: 20000 });

		// The redirect lands on the all-clusters list, whose first page (10
		// rows) does not reach a name sorting this late, so filter by cluster.
		await page.goto('/vms?cluster=default');
		const row = page.locator('[data-testid="vm-row"]', { hasText: 'web-e2e-01' });
		await expect(row).toBeVisible({ timeout: 20000 });
		await expect(row).toContainText(/running/i);
	});

	test('simple mode: an empty name shows an inline error and blocks submit', async ({ page }) => {
		await signInAlice(page.request);
		// Locale defaults to fr (locale.svelte.ts DEFAULT_LOCALE) unless a
		// preference is stored - force en so the assertions below are
		// deterministic regardless of the host's default.
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await page.goto('/vms/create');

		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByRole('radio', { name: /Medium/ }).check();

		// Errors stay hidden until submit (or blur) is attempted (DESIGN.md §6.2).
		await expect(page.getByText('Name is required.')).toHaveCount(0);
		await page.getByRole('button', { name: 'Create this machine' }).click();

		// Submitting an empty name reveals the inline error, focuses Name, and blocks submit.
		await expect(page.getByText('Name is required.')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Create this machine' })).toBeDisabled();
		await expect(page).toHaveURL(/\/vms\/create$/);

		// A valid name clears the error and re-enables submit.
		await page.getByLabel('Name').fill('web-e2e-emptyname');
		await expect(page.getByText('Name is required.')).toHaveCount(0);
		await expect(page.getByRole('button', { name: 'Create this machine' })).toBeEnabled();
	});

	test('detailed mode: explicit node/storage/bridge create the exact VM', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms/create');

		await page.getByRole('button', { name: /Detailed/ }).click();
		await page.getByLabel('Name').fill('web-e2e-02');
		await page.getByLabel('Node').selectOption('pve-node-02');
		await page.getByRole('tab', { name: 'Disk' }).click();
		await page.getByLabel('Storage').selectOption('ceph-data');
		await page.getByRole('tab', { name: 'Network' }).click();
		// vmbr2 is the bridge approved on pve-node-02; vmbr0/vmbr1 live on
		// pve-node-01, so they are not offered for this node.
		await page.getByLabel('Bridge').selectOption('vmbr2');

		await page.getByRole('tab', { name: 'Review' }).click();
		await expect(page.getByTestId('review-summary')).toContainText('vmbr2');
		await page.getByRole('switch', { name: 'Show the JSON request' }).click();

		const outgoing = await page.locator('[data-testid="review-request"]').textContent();
		expect(outgoing).toContain('"node": "pve-node-02"');
		expect(outgoing).toContain('"bridge": "vmbr2"');
		expect(outgoing).not.toContain('profileId');

		submittedNames.push('web-e2e-02');
		await page.getByRole('button', { name: 'Create VM' }).click();
		await expect(page).toHaveURL(/\/vms$/);
		await expect(page.getByText('VM "web-e2e-02" created')).toBeVisible({ timeout: 20000 });
	});

	test('detailed ISO create: boot disk bus and an extra disk reach the request', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms/create');

		await page.getByRole('button', { name: /Detailed/ }).click();
		await page.getByLabel('Name').fill('web-e2e-disks');
		await page.getByLabel('Node').selectOption('pve-node-02');
		await page.getByRole('tab', { name: 'Disk' }).click();
		await page.getByLabel('Storage').first().selectOption('ceph-data');
		await page.getByLabel('Bus').first().selectOption('virtio');

		await expect(page.getByTestId('disk-total')).toHaveCount(0);
		await page.getByRole('button', { name: 'Add disk' }).click();
		const row = page.getByTestId('extra-disk-row');
		await expect(row).toHaveCount(1);
		await row.getByLabel('Bus').selectOption('sata');
		await row.getByLabel('Storage').selectOption('ceph-data');
		await row.getByLabel('Size').fill('5');
		await expect(page.getByTestId('disk-total')).toContainText('2 disks');

		await page.getByRole('tab', { name: 'Network' }).click();
		await page.getByLabel('Bridge').selectOption('vmbr2');
		await page.getByRole('tab', { name: 'Review' }).click();
		await page.getByRole('switch', { name: 'Show the JSON request' }).click();

		const outgoing = (await page.getByTestId('review-request').textContent()) ?? '';
		expect(outgoing).toContain('"bus": "virtio"');
		expect(outgoing).toContain('"bus": "sata"');
		expect(outgoing).toContain('"sizeGB": 5');

		submittedNames.push('web-e2e-disks');
		await page.getByRole('button', { name: 'Create VM' }).click();
		await expect(page).toHaveURL(/\/vms$/);
		await expect(page.getByText('VM "web-e2e-disks" created')).toBeVisible({ timeout: 20000 });
	});

	test('no draft: reloading mid-fill starts fresh', async ({ page }) => {
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await signInAlice(page.request);
		await page.goto('/vms/create');

		await page.getByRole('button', { name: /Detailed/ }).click();
		await page.getByLabel('Name').fill('web-e2e-nodraft');

		await page.reload();

		// Nothing is persisted: the reload returns to the chooser, and re-entering
		// detailed mode starts with an empty form.
		await expect(page.getByText(/Draft saved|will be restored/)).toHaveCount(0);
		await expect(page.getByRole('button', { name: /Detailed/ })).toBeVisible();
		await page.getByRole('button', { name: /Detailed/ }).click();
		await expect(page.getByLabel('Name')).toHaveValue('');
	});

	test('catalog enforcement: a direct API call outside the catalog is rejected', async ({ page }) => {
		await signInAlice(page.request);

		// SC-004: no UI dropdown involved - a raw request with an unapproved storage.
		submittedNames.push('web-e2e-03');
		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: {
				cluster: 'default',
				name: 'web-e2e-03',
				node: 'pve-node-01',
				cpuCores: 1,
				memoryMB: 1024,
				disk: { storage: 'not-a-real-storage', sizeGB: 20 },
				network: [{ bridge: 'vmbr0', model: 'virtio' }]
			}
		});
		expect(response.status()).toBe(400);
		const body = (await response.json()) as { code: string };
		expect(body.code).toBe('not_approved');
	});

	test('pool non-forgeability: a forged pool field has no effect', async ({ page }) => {
		await signInAlice(page.request);

		// SC-003: strict decoding rejects the unknown field outright; either
		// way no VM is created with a pool other than alice's.
		submittedNames.push('web-e2e-04');
		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: {
				cluster: 'default',
				name: 'web-e2e-04',
				profileId: 'small',
				pool: 'pvmss-bob'
			}
		});
		expect([202, 400]).toContain(response.status());
		if (response.status() === 202) {
			const created = (await response.json()) as { vmid: number };
			const list = await page.request.get('/api/v1/vms?scope=all&pageSize=100');
			const vms = (await list.json()) as { items: { vmid: number; pool: string }[] };
			const createdVm = vms.items.find((item) => item.vmid === created.vmid);
			// The Index may not reflect it yet (task still running); the pool
			// check happens in the Go suite - here it suffices that creation did
			// not adopt the forged value when observable.
			if (createdVm !== undefined) {
				expect(createdVm.pool).toBe('pvmss-alice');
			}
		}
	});

	test('a cloud-init template takes the login typed in the simple form', async ({ page }) => {
		// Approving twice is harmless: admin-catalog.spec.ts leaves it approved.
		const admin = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(admin.status()).toBe(200);
		const approval = await page.request.post('/api/v1/admin/templates/toggle', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', vmid: 9000, enabled: true }
		});
		expect(approval.status(), await approval.text()).toBe(200);

		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByRole('radio', { name: /Ready-made system/ }).check({ force: true });
		const login = page.getByTestId('vm-create-login');
		await expect(login).toHaveCount(0);
		await page.getByLabel('Template').selectOption('9000');

		const name = `web-e2e-login-${Date.now() % 100000}`;
		await page.getByTestId('vm-create-name').fill(name);
		await login.getByLabel('User name').fill('alice');
		const password = login.getByLabel('Password', { exact: true });
		await password.fill('short');
		await password.blur();
		await expect(login.getByRole('alert')).toContainText('8 to 128 characters');

		await password.fill('correct horse');
		await expect(login.getByRole('alert')).toHaveCount(0);
		submittedNames.push(name);
		const accepted = page.waitForResponse((response) => response.url().endsWith('/api/v1/vms') && response.request().method() === 'POST');
		await page.getByTestId('vm-create-submit').click();
		const response = await accepted;
		expect(response.status(), await response.text()).toBe(202);
		const created = (await response.json()) as { vmid: number; creationId: number };
		await expectCreationDone(page.request, created.creationId);

		await expect
			.poll(async () => {
				const config = await page.request.get(`/api/v1/vms/default/${created.vmid}/cloudinit`);
				return config.ok() ? ((await config.json()) as { user: string }).user : '';
			})
			.toBe('alice');
	});

	test('a clone started before a reload is still reported in the bell', async ({ page }) => {
		const admin = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(admin.status()).toBe(200);
		await page.request.post('/api/v1/admin/templates/toggle', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', vmid: 9000, enabled: true }
		});
		await signInAlice(page.request);
		const name = `web-e2e-left-${Date.now() % 100000}`;
		submittedNames.push(name);
		// No page is open while the clone is made.
		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: { cluster: 'default', name, templateId: 9000, disk: { sizeGB: 0 }, network: [] }
		});
		expect(response.status(), await response.text()).toBe(202);
		await expectCreationDone(page.request, ((await response.json()) as { creationId: number }).creationId);

		await page.goto('/vms');
		await page.getByTestId('notification-bell').click();
		await expect(page.getByRole('menuitem', { name: new RegExp(name) })).toBeVisible();
	});

	test('an address range gives a new machine a fixed address', async ({ page }) => {
		const signInAdmin = async (): Promise<void> => {
			const admin = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
			expect(admin.status()).toBe(200);
		};
		await signInAdmin();
		await page.goto('/admin/bridges');
		await page.getByTestId('ip-range-add').click();
		const dialog = page.getByRole('dialog');
		await dialog.getByLabel('Bridge').selectOption('vmbr0');
		await dialog.getByLabel('First address').fill('10.20.0.20');
		await dialog.getByLabel('Last address').fill('10.20.0.10');
		await dialog.getByLabel('Gateway').fill('10.20.0.1');
		await page.getByTestId('ip-range-save').click();
		await expect(dialog.getByRole('alert')).toContainText('Range refused');
		await dialog.getByLabel('First address').fill('10.20.0.10');
		await dialog.getByLabel('Last address').fill('10.20.0.20');
		await page.getByTestId('ip-range-save').click();
		await expect(page.getByTestId('ip-range-row')).toContainText('0 / 11');

		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByRole('radio', { name: /Ready-made system/ }).check({ force: true });
		await page.getByLabel('Template').selectOption('9000');
		await expect(page.getByTestId('vm-create-fixed-address')).toBeVisible();
		const name = `web-e2e-address-${Date.now() % 100000}`;
		await page.getByTestId('vm-create-name').fill(name);
		submittedNames.push(name);
		const accepted = page.waitForResponse((response) => response.url().endsWith('/api/v1/vms') && response.request().method() === 'POST');
		await page.getByTestId('vm-create-submit').click();
		const response = await accepted;
		expect(response.status(), await response.text()).toBe(202);
		const created = (await response.json()) as { vmid: number; creationId: number };
		await expectCreationDone(page.request, created.creationId);
		await expect
			.poll(async () => (await page.request.get(`/api/v1/vms/default/${created.vmid}/cloudinit`)).status())
			.toBe(200);
		await page.goto(`/vms/default/${created.vmid}`);
		await expect(page.getByTestId('vm-fixed-address')).toContainText('10.20.0.10/24');

		await signInAdmin();
		await page.goto('/admin/bridges');
		await expect(page.getByTestId('ip-range-row')).toContainText('1 / 11');
		await page.getByRole('button', { name: 'Delete the range of vmbr0' }).click();
		await page.getByTestId('ip-range-remove-confirm').click();
		await expect(page.getByTestId('ip-range-row')).toHaveCount(0);
	});

	test('a template built from a cloud image is offered to users', async ({ page }) => {
		const admin = await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		expect(admin.status()).toBe(200);
		// The image is on the first node. Its approvals are shared server state:
		// give them back as they were for the later specs.
		const toggle = async (kind: string, item: object, enabled: boolean): Promise<void> => {
			const response = await page.request.post(`/api/v1/admin/${kind}/toggle`, {
				headers: await csrfHeaders(page.request),
				data: { cluster: 'default', ...item, enabled }
			});
			expect(response.status(), await response.text()).toBe(200);
		};
		const storage = { name: 'local-lvm', node: 'pve-node-01' };
		const bridge = { name: 'vmbr0', node: 'pve-node-01' };
		const before = (await (await page.request.get('/api/v1/admin/cloud-images?cluster=default')).json()) as {
			nodes: { name: string; approved: boolean; diskStorages: string[]; bridges: { name: string }[] }[];
		};
		const first = before.nodes.find((node) => node.name === 'pve-node-01');
		const node = { name: 'pve-node-01' };
		await toggle('nodes', node, true);
		await toggle('storages', storage, true);
		await toggle('bridges', bridge, true);
		await page.goto('/admin/cloud-images');
		// Shared by two nodes, listed once.
		await page.getByTestId('cloud-image-search').fill('ubuntu');
		await expect(page.getByTestId('cloud-image-row')).toHaveText(/pve-node-01\s*pve-node-02/);
		await page.getByTestId('cloud-image-reset-filters').click();
		await page
			.getByTestId('cloud-image-row')
			.filter({ hasText: 'debian-13-genericcloud-amd64.qcow2' })
			.getByTestId('cloud-image-add')
			.click();
		await expect(page.getByLabel('Source')).toContainText('debian-13-genericcloud-amd64.qcow2');
		await expect(page.getByLabel('Template node')).toHaveValue('pve-node-01');
		const name = `e2e-image-${Date.now() % 100000}`;
		await page.getByLabel('Template name').fill(name);
		await page.getByTestId('cloud-image-start').click();
		const row = page.getByTestId('cloud-image-build').filter({ hasText: name });
		await expect(row).toContainText('Created and approved', { timeout: 30_000 });
		await page.goto('/admin/templates');
		await expect(page.getByTestId('template-name').filter({ hasText: name })).toBeVisible();
		const [build] = (await (await page.request.get('/api/v1/admin/template-builds?cluster=default')).json()) as [{ vmid: number }];
		await toggle('storages', storage, first?.diskStorages.includes(storage.name) ?? false);
		await toggle('bridges', bridge, first?.bridges.some((item) => item.name === bridge.name) ?? false);

		await signInAlice(page.request);
		await page.goto('/vms/create');
		await page.getByRole('button', { name: /Simple/ }).click();
		await page.getByRole('radio', { name: /Ready-made system/ }).check({ force: true });
		await expect(page.getByLabel('Template').locator('optgroup[label^="Cloud images"] option', { hasText: name })).toHaveCount(1);

		await page.request.post('/api/v1/auth/admin-login', { data: { password: 'pvmss-e2e-admin' } });
		await toggle('templates', { vmid: build.vmid }, false);
		await toggle('nodes', node, first?.approved ?? false);
	});

	test('admin cannot create a VM: the self-service portal requires a pool', async ({ page }) => {
		const login = await page.request.post('/api/v1/auth/admin-login', {
			data: { password: 'pvmss-e2e-admin' }
		});
		expect(login.status()).toBe(200);

		const response = await page.request.post('/api/v1/vms', {
			headers: await csrfHeaders(page.request),
			data: {
				cluster: 'default',
				name: 'web-e2e-admin-01',
				profileId: 'small'
			}
		});
		// VM ownership requires a personal pool, which admins do not have
		// (vm/create.go: ErrAdminCannotCreate).
		expect(response.status()).toBe(403);
		expect(((await response.json()) as { code: string }).code).toBe('admin_cannot_create');
	});
});

test('a blocked pool user keeps VM access without create or clone controls', async ({ page }) => {
	await signInAlice(page.request);
	await page.route('**/api/v1/auth/me', async (route) => {
		const response = await route.fetch();
		await route.fulfill({ response, json: { ...((await response.json()) as Record<string, unknown>), creationBlocked: true } });
	});
	await page.goto('/vms/create');
	await expect(page).toHaveURL(/\/dashboard$/);
	await expect(page.getByTestId('dashboard-create-machine')).toHaveCount(0);
	await page.goto('/vms/default/100');
	await page.getByTestId('vm-action-menu').click();
	await expect(page.getByRole('menu')).toBeVisible();
	await expect(page.getByTestId('vm-menu-clone')).toHaveCount(0);
});
