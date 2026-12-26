import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// Full WCAG 2.2 A/AA axe scan of the main user and admin screens: both themes
// on desktop, light on a phone viewport (the responsive table and drawer are
// the layouts that only exist there). contrast-aa.spec.ts pins specific
// audited elements; this one keeps every rule on so a new unlabelled control,
// broken ARIA or undersized target fails the suite.
const ADMIN_PASSWORD = 'pvmss-e2e-admin';

async function signInAlice(page: Page): Promise<void> {
	const response = await page.request.post('/api/v1/auth/login', { data: { username: 'alice', password: 'pvmss-alice', cluster: 'default' } });
	expect(response.status()).toBe(200);
}

async function signInAdmin(page: Page): Promise<void> {
	const response = await page.request.post('/api/v1/auth/admin-login', { data: { password: ADMIN_PASSWORD } });
	expect(response.status()).toBe(200);
}

const PUBLIC_ROUTES = ['/login', '/admin/login'];
const USER_ROUTES = ['/vms', '/vms/default/100', '/vms/create'];
const ADMIN_ROUTES = ['/admin', '/admin/vms', '/admin/nodes', '/admin/templates', '/admin/cloud-images', '/admin/cloud-images/new', '/admin/profiles', '/admin/tags', '/admin/policy', '/admin/clusters'];

interface RouteScenario {
	path: string;
	signIn?: (page: Page) => Promise<void>;
}

const ROUTES: RouteScenario[] = [
	...PUBLIC_ROUTES.map((path) => ({ path })),
	...USER_ROUTES.map((path) => ({ path, signIn: signInAlice })),
	...ADMIN_ROUTES.map((path) => ({ path, signIn: signInAdmin }))
];

interface Scan {
	label: string;
	colorScheme: 'light' | 'dark';
	/** Omitted for the desktop default viewport. */
	viewport?: { width: number; height: number };
}

const SCANS: Scan[] = [
	{ label: 'light', colorScheme: 'light' },
	{ label: 'dark', colorScheme: 'dark' },
	{ label: 'light on mobile', colorScheme: 'light', viewport: { width: 390, height: 844 } }
];

for (const scan of SCANS) {
	for (const route of ROUTES) {
		test(`${route.path} has no WCAG A/AA violations in ${scan.label}`, async ({ page }) => {
			await page.emulateMedia({ colorScheme: scan.colorScheme });
			if (scan.viewport) await page.setViewportSize(scan.viewport);
			if (route.signIn) await route.signIn(page);
			await page.goto(route.path);
			await expect(page.locator('main h1')).toBeVisible({ timeout: 10_000 });
			await page.waitForLoadState('networkidle');

			// axe-core ships target-size (WCAG 2.2 AA) disabled, so the wcag22aa
			// tag alone would add nothing; enable it explicitly.
			const { violations } = await new AxeBuilder({ page })
				.options({ rules: { 'target-size': { enabled: true } } })
				.withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
				.analyze();
			const offenders = violations.flatMap((v) => v.nodes.map((node) => `[${v.id}] ${node.target.join(' ')}: ${node.failureSummary ?? v.help}`));
			expect(offenders).toEqual([]);
		});
	}
}
