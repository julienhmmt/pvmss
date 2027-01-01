import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// Ticket 31: text contrast stays at WCAG AA on the screens that failed the
// 2026-10-21 audit, in both modes for each palette.
// Named to run after admin-catalog.spec.ts, which approves the template whose
// "Recommended" badge failed; each route asserts its audited element is shown,
// so a pass is never a pass on a page without it.
const ADMIN_PASSWORD = 'pvmss-e2e-admin';

async function signInAlice(page: Page): Promise<void> {
	const response = await page.request.post('/api/v1/auth/login', { data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' } });
	expect(response.status()).toBe(200);
}

async function signInAdmin(page: Page): Promise<void> {
	const response = await page.request.post('/api/v1/auth/admin-login', { data: { password: ADMIN_PASSWORD } });
	expect(response.status()).toBe(200);
}

interface Route {
	path: string;
	signIn: (page: Page) => Promise<void>;
	/** The audited element; the check fails if it is not on screen. */
	ready: string;
	open?: (page: Page) => Promise<void>;
}

const ROUTES: Route[] = [
	// Stopped machines are listed in the quieter text color.
	{ path: '/dashboard', signIn: signInAlice, ready: '[data-testid="dashboard-fleet-vm-off"]' },
	// The wizard is behind the mode chooser.
	{ path: '/vms/create', signIn: signInAlice, ready: '[data-testid="source-card-template"]', open: (page) => page.getByRole('button', { name: /Simple/ }).click() },
	// VM 100 runs in the mock dataset, so its metrics stream shows "Live".
	// The badge sits on the Overview panel - switching tabs hides it, so the
	// scan covers the overview and the folder tab bar together.
	{ path: '/vms/default/100', signIn: signInAlice, ready: '[data-testid="vm-metrics-stream-live"]' },
	{ path: '/admin/policy/nodes', signIn: signInAdmin, ready: '[data-testid="node-details-link"]' }
];

const palettes = ['braise', 'ardoise', 'encre', 'boreal', 'obsidienne'];
const modes = ['light', 'dark'] as const;
for (const { palette, colorScheme } of modes.flatMap((colorScheme) => palettes.map((palette) => ({ palette, colorScheme })))) {
	test.describe(`${colorScheme} / ${palette}`, () => {
		test.beforeEach(async ({ page }) => {
			await page.emulateMedia({ colorScheme });
			await page.addInitScript((name) => localStorage.setItem('pvmss-dark-palette-v1', name), palette);
		});

		test('switch thumb contrasts with its track in both positions', async ({ page }) => {
			await signInAdmin(page);
			await page.goto('/admin/policy');
			const toggle = page.getByRole('switch', { name: 'Unlimited' });
			await expect(toggle).toBeVisible();
			await expect(page.locator('html')).toHaveAttribute('data-palette', palette);

			// Exercise the local draft only, without saving a policy change.
			const initial = await toggle.isChecked();
			for (const checked of [initial, !initial]) {
				if (checked !== initial) await toggle.click();
				await expect(toggle).toBeChecked({ checked });
				const contrast = await toggle.evaluate(async (button) => {
					const track = button.querySelector('span')!;
					const thumb = track.querySelector('span')!;
					await Promise.all(button.getAnimations({ subtree: true }).map((animation) => animation.finished));
					// Convert both OKLCH and RGB through the browser's sRGB canvas.
					const ctx = document.createElement('canvas').getContext('2d')!;
					function luminance(element: Element) {
						ctx.fillStyle = getComputedStyle(element).backgroundColor;
						ctx.fillRect(0, 0, 1, 1);
						const pixel = ctx.getImageData(0, 0, 1, 1).data;
						function linear(channel: number) {
							const c = channel / 255;
							return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
						}
						return 0.2126 * linear(pixel[0]!) + 0.7152 * linear(pixel[1]!) + 0.0722 * linear(pixel[2]!);
					}
					const a = luminance(track);
					const b = luminance(thumb);
					return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
				});
				expect.soft(contrast, `checked=${checked}`).toBeGreaterThanOrEqual(3);
			}
		});

		for (const route of ROUTES) {
			test(`${route.path} meets AA text contrast`, async ({ page }) => {
				await route.signIn(page);
				await page.goto(route.path);
				await route.open?.(page);
				await expect(page.locator(route.ready).first()).toBeVisible({ timeout: 10_000 });

				const { violations } = await new AxeBuilder({ page }).withRules(['color-contrast']).analyze();
				const offenders = violations.flatMap((violation) => violation.nodes.map((node) => `${node.target.join(' ')}: ${node.any[0]?.message ?? ''}`));
				expect(offenders).toEqual([]);
			});
		}
	});
}
