import { spawn, type ChildProcess } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { test, expect } from '@playwright/test';

// First start needs an instance with no administrator, so the spec starts its
// own from the binary .dev/demo.sh built. The Docker suite has none and skips.
const root = resolve(process.cwd(), '..');
const binary = join(root, '.dev/tmp/bin/pvmss');
const port = '50109';
const base = `http://127.0.0.1:${port}`;

test.describe('First start', () => {
	let server: ChildProcess | undefined;
	let data = '';
	let output = '';

	test.afterAll(() => {
		server?.kill();
		if (data) rmSync(data, { recursive: true, force: true });
	});

	test('only the holder of the printed code creates the administrator', async ({ page }) => {
		test.skip(!existsSync(binary), 'needs the binary built by .dev/demo.sh');
		data = mkdtempSync(join(tmpdir(), 'pvmss-setup-'));
		server = spawn(binary, [], {
			env: {
				PATH: process.env.PATH,
				PVMSS_PORT: port,
				PVMSS_HOST: '127.0.0.1',
				PVMSS_DB_PATH: join(data, 'pvmss.db'),
				PVMSS_WEB_DIR: join(root, 'web/build'),
				PVMSS_COOKIE_SECURE: 'false',
				SESSION_SECRET: 'setup-e2e-secret-with-at-least-thirty-two-bytes'
			}
		});
		server.stdout?.on('data', (chunk) => (output += chunk));
		server.stderr?.on('data', (chunk) => (output += chunk));
		await expect.poll(() => /setup code: (\S+)/.test(output)).toBe(true);
		const code = /setup code: (\S+)/.exec(output)![1]!;
		await page.addInitScript(() => localStorage.setItem('pvmss-locale', 'en'));
		await expect.poll(async () => (await fetch(`${base}/health`).catch(() => undefined)) !== undefined).toBe(true);

		await page.goto(`${base}/setup`);
		await page.getByLabel('Setup code').fill('AAAA-BBBB-CCCC');
		await page.getByLabel('Username').fill('owner');
		await page.getByLabel('Password', { exact: false }).first().fill('a-long-password');
		await page.getByLabel('Confirm password').fill('a-long-password');
		await page.getByRole('button', { name: 'Create administrator' }).click();
		await expect(page.getByText('Wrong setup code')).toBeVisible();

		await page.getByLabel('Setup code').fill(code);
		await page.getByRole('button', { name: 'Create administrator' }).click();
		await expect(page.getByRole('heading', { name: 'Connect your first Proxmox cluster' })).toBeVisible();
	});
});
