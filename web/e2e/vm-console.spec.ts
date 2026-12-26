import { test, expect, type APIRequestContext } from '@playwright/test';
import { csrfHeaders } from './support/csrf';

async function signInAlice(request: APIRequestContext): Promise<void> {
	const response = await request.post('/api/v1/auth/login', {
		data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' }
	});
	expect(response.status()).toBe(200);
}

test.describe('T10 VM console VNC', () => {
	test.describe.configure({ mode: 'serial' });

	test('P1: open a console and see the mock screen', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100');

		// The console button in the VM header navigates in the same tab.
		await expect(page.getByTestId('vm-console-open')).toBeVisible();
		await page.getByTestId('vm-console-open').click();

		// The console route loads.
		await expect(page).toHaveURL(/\/vms\/default\/100\/console$/);
		await expect(page.getByTestId('vm-console-title')).toContainText('VM 100 Console');

		// The status badge transitions from connecting to connected - the mock
		// RFB server completes the handshake immediately, so this should happen
		// within a few seconds.
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', /^(connected|connecting)$/, { timeout: 10000 });
		// Wait for the connected state specifically.
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });
	});

	test('P2: toolbar controls are visible and the scale toggle works', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		// Wait for connection.
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// The toolbar is visible with all controls.
		await expect(page.getByTestId('vm-console-toolbar')).toBeVisible();
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: On');
		await expect(page.getByTestId('vm-console-ctrlaltdel')).toBeVisible();
		await expect(page.getByTestId('vm-console-disconnect')).toBeVisible();

		// Toggle scale off.
		await page.getByTestId('vm-console-scale').click();
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: Off');

		// Toggle back on.
		await page.getByTestId('vm-console-scale').click();
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: On');
	});

	test('T01: pop-out control opens the console in a second, independent window', async ({ page, context }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });
		await expect(page.getByTestId('vm-console-popout')).toBeVisible();

		const [popup] = await Promise.all([
			context.waitForEvent('page'),
			page.getByTestId('vm-console-popout').click()
		]);

		await expect(popup).toHaveURL(/\/vms\/default\/100\/console$/);
		// Locale-agnostic: only asserts the vmid is present, not English word
		// order - see the pre-existing locale-negotiation note above.
		await expect(popup.getByTestId('vm-console-title')).toContainText('100');
		await expect(popup.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// Both windows are independently connected - closing the popup does not
		// disturb the original window's session.
		await popup.close();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected');
	});

	test('T01: pop-out shows a message when the browser blocks the popup', async ({ page }) => {
		await signInAlice(page.request);

		// Simulate a browser/extension popup blocker: window.open returns null.
		await page.addInitScript(() => {
			window.open = () => null;
		});
		await page.goto('/vms/default/100/console');

		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });
		await expect(page.getByTestId('vm-console-popout-blocked')).toBeHidden();

		await page.getByTestId('vm-console-popout').click();
		await expect(page.getByTestId('vm-console-popout-blocked')).toBeVisible();
	});

	test('T06: Ctrl+K inside the console reaches the guest, not the command palette', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		await page.getByTestId('vm-console-container').click();
		await page.keyboard.press('ControlOrMeta+k');
		await page.waitForTimeout(300);
		await expect(page.getByRole('dialog')).toHaveCount(0);
	});

	test('P2: disconnect and reconnect', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// Disconnect.
		await page.getByTestId('vm-console-disconnect').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'disconnected');
		await expect(page.getByTestId('vm-console-disconnected')).toBeVisible();

		// Reconnect.
		await page.getByTestId('vm-console-reconnect').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });
	});

	test('text console shows what the guest prints', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');
		await page.getByTestId('vm-console-mode-text').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// The mock guest echoes keystrokes as raw bytes, like a real terminal.
		await page.locator('.xterm-screen').click();
		await page.keyboard.type('uname é');
		await expect(page.locator('.xterm-rows')).toContainText('uname é');
	});

	test('P3: clipboard from VM is visible (SC-005)', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// The mock RFB server sends a ServerCutText right after ServerInit with
		// the fixture string "hello from the mock console". noVNC dispatches a
		// clipboard event, which the store surfaces as the clipboard preview.
		await expect(page.getByTestId('vm-console-clipboard-preview')).toContainText('hello from the mock console', { timeout: 10000 });

		// The "Copy from VM" button is enabled because the clipboard has content.
		await expect(page.getByTestId('vm-console-copy-from-vm')).toBeEnabled();
	});

	test('SC-002: a non-owner cannot obtain a console ticket', async ({ request }) => {
		// Bob cannot open a console for VM 100 (owned by alice).
		await request.post('/api/v1/auth/login', { data: { username: 'bob', password: 'pvmss-bob', cluster: 'default' } });
		const response = await request.post('/api/v1/vms/default/100/vnc-ticket', {
			headers: await csrfHeaders(request)
		});
		expect(response.status()).toBe(403);
		const body = (await response.json()) as { code: string };
		expect(body.code).toBe('forbidden');
	});

	test('T038: full open → scale → Ctrl+Alt+Del → clipboard → disconnect → reconnect sequence', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		// 1. Open - the mock screen connects.
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// 2. Scale toggle.
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: On');
		await page.getByTestId('vm-console-scale').click();
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: Off');
		await page.getByTestId('vm-console-scale').click();
		await expect(page.getByTestId('vm-console-scale')).toContainText('Scale: On');

		// 3. Ctrl+Alt+Del - the mock server accepts it without closing.
		await page.getByTestId('vm-console-ctrlaltdel').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected');

		// 4. Clipboard - the mock server's ServerCutText surfaces.
		await expect(page.getByTestId('vm-console-clipboard-preview')).toContainText('hello from the mock console', { timeout: 10000 });

		// 5. Disconnect.
		await page.getByTestId('vm-console-disconnect').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'disconnected');

		// 6. Reconnect - a fresh ticket is requested.
		await page.getByTestId('vm-console-reconnect').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });
	});

	test('T030: clean disconnect keeps the route mounted - the boundary fallback is NOT shown', async ({ page }) => {
		await signInAlice(page.request);
		await page.goto('/vms/default/100/console');

		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'connected', { timeout: 15000 });

		// A clean, expected disconnect via the toolbar button.
		await page.getByTestId('vm-console-disconnect').click();
		await expect(page.getByTestId('vm-console-status')).toHaveAttribute('data-state', 'disconnected');

		// The route heading is still in the DOM - the route did not unmount.
		await expect(page.getByTestId('vm-console-title')).toContainText('VM 100 Console');

		// The disconnected fallback UI is visible, not an error page.
		await expect(page.getByTestId('vm-console-disconnected')).toBeVisible();

		// The boundary fallback is NOT shown - this was a clean disconnect,
		// not a render-time crash.
		await expect(page.getByTestId('vm-console-boundary-fallback')).toBeHidden();
	});

	test('SC-004: boundary catches a render-time error - the fallback is shown and the route stays mounted', async ({ page }) => {
		await signInAlice(page.request);

		// Set the test-only global before navigation so VmConsole.svelte throws
		// during component initialization - a render-time error that the
		// <svelte:boundary> in +page.svelte must catch (SC-004, AC04 §4).
		// Svelte 5 boundaries only catch render/effect errors, not event-
		// handler or async errors, so this is the only reliable way to
		// exercise the failed snippet. Deliberately not a URL query parameter - 
		// see VmConsole.svelte's comment on why.
		await page.addInitScript(() => {
			window.__pvmssForceConsoleBoundaryError = true;
		});
		await page.goto('/vms/default/100/console');

		// The boundary fallback IS shown - the render-time throw was caught.
		await expect(page.getByTestId('vm-console-boundary-fallback')).toBeVisible({ timeout: 10000 });

		// The route heading is still in the DOM - the surrounding route did
		// not unmount. This is the core SC-004 guarantee: the boundary walls
		// off the failure, the rest of the page stays intact.
		await expect(page.getByTestId('vm-console-title')).toContainText('VM 100 Console');
	});

	test('a machine with a US keyboard asks nothing, and the adaptation can be stopped', async ({ page }) => {
		await signInAlice(page.request);
		await page.route(/\/api\/v1\/vms\/default\/100$/, async (route) => {
			const response = await route.fetch();
			await route.fulfill({ response, json: { ...((await response.json()) as Record<string, unknown>), keyboard: 'en-us' } });
		});
		await page.goto('/vms/default/100/console');
		const toggle = page.getByTestId('vm-console-keyboard-toggle');
		await expect(page.getByTestId('vm-console-keyboard')).toBeVisible();
		await expect(toggle).toBeHidden();

		await page.getByText('Wrong characters when you type?').click();
		await toggle.click();
		await expect(toggle).toHaveText('Adapt again');

		// The browser remembers it for this machine.
		await page.reload();
		await page.getByText('Wrong characters when you type?').click();
		await toggle.click();
		await expect(toggle).toHaveText('Stop adapting');
	});
});
