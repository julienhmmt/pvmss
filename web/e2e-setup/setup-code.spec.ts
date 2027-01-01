import { spawn, type ChildProcess } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { expect, test } from '@playwright/test';

const port = 50109;
const base = `http://127.0.0.1:${port}`;
let server: ChildProcess;
let data: string;
let output = '';

test.beforeAll(async () => {
	data = mkdtempSync(join(tmpdir(), 'pvmss-setup-'));
	server = spawn(resolve('../.dev/tmp/bin/pvmss'), [], {
		env: {
			PATH: process.env.PATH,
			PVMSS_HOST: '127.0.0.1',
			PVMSS_PORT: String(port),
			PVMSS_DB_PATH: join(data, 'pvmss.db'),
			PVMSS_WEB_DIR: resolve('build'),
			PVMSS_COOKIE_SECURE: 'false',
			LOG_FORMAT: 'console',
			LOG_OUTPUT: 'stdout',
			SESSION_SECRET: 'setup-e2e-session-secret-with-thirty-two-bytes'
		}
	});
	server.stdout?.on('data', (chunk) => (output += chunk));
	server.stderr?.on('data', (chunk) => (output += chunk));
	await expect.poll(async () => fetch(`${base}/health`).then((r) => r.status, () => 0)).toBe(200);
});

test.afterAll(() => {
	server.kill();
	rmSync(data, { recursive: true, force: true });
});

test('the administrator can only be created with the printed code', async ({ page }) => {
	const status: unknown = await (await page.request.get(`${base}/api/v1/setup`)).json();
	expect(status).toMatchObject({ required: true, needsAdmin: true });

	const create = (code: string) =>
		page.request.post(`${base}/api/v1/setup/admin`, { data: { code, username: 'owner', password: 'e2e-first-admin-password' } });

	expect((await create('not-the-code')).status()).toBeGreaterThanOrEqual(400);

	const code = /setup ?code\W+(?:code=)?"?([A-Za-z0-9-]{6,})/i.exec(output)?.[1];
	expect(code, output).toBeDefined();
	expect((await create(code!)).ok()).toBe(true);
	// Once an administrator exists, the code opens nothing.
	expect((await create(code!)).ok()).toBe(false);
});
