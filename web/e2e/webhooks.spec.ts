import { createHmac } from 'node:crypto';
import { createServer, type IncomingHttpHeaders, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { networkInterfaces } from 'node:os';
import { expect, test } from '@playwright/test';
import { signInAdmin } from './support/admin';
import { csrfHeaders } from './support/csrf';

const API = '/api/v1/admin/notifications/webhooks';
const NAME = 'e2e-hook';
const SECRET = 'e2e-webhook-secret-of-sufficient-length';
// PVMSS always refuses loopback, so the receiver listens on a private interface.
const ADDRESS = Object.values(networkInterfaces())
	.flat()
	.find((item) => item?.family === 'IPv4' && !item.internal && /^(10|192\.168|172\.(1[6-9]|2\d|3[01]))\./.test(item.address))
	?.address;

test.describe('Webhooks', () => {
	const received: { headers: IncomingHttpHeaders; body: string }[] = [];
	let server: Server;
	let url: string;

	test.skip(ADDRESS === undefined, 'needs a private IPv4 interface');

	test.beforeAll(async () => {
		server = createServer((req, res) => {
			let body = '';
			req.on('data', (chunk) => (body += chunk));
			req.on('end', () => {
				received.push({ headers: req.headers, body });
				res.end();
			});
		});
		await new Promise<void>((resolve) => server.listen(0, ADDRESS, resolve));
		url = `http://${ADDRESS}:${(server.address() as AddressInfo).port}/hook`;
	});

	test.afterAll(async ({ request }) => {
		await signInAdmin(request);
		const { webhooks } = (await (await request.get(API)).json()) as { webhooks: { id: number; name: string }[] };
		for (const { id, name } of webhooks) {
			if (name === NAME) await request.delete(`${API}/${id}`, { headers: await csrfHeaders(request) });
		}
		server.close();
	});

	test('an administrator adds a webhook, sends a signed test and deletes it', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/settings?tab=notifications');
		await page.getByRole('button', { name: 'Add a webhook' }).click();
		await page.getByRole('textbox', { name: 'Name' }).fill(NAME);
		await page.getByRole('combobox', { name: 'Format' }).selectOption({ label: 'JSON (generic)' });
		await page.getByRole('textbox', { name: 'Webhook URL' }).fill('http://127.0.0.1:9/hook');
		await page.getByRole('textbox', { name: /^Signing secret/ }).fill(SECRET);
		await page.getByRole('checkbox', { name: 'New quota request' }).check();
		// Plain http needs the private network option.
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByRole('alert')).toBeVisible();
		// Loopback stays refused even when private addresses are allowed.
		await page.getByRole('checkbox', { name: 'Allow private network addresses' }).check();
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByRole('alert')).toBeVisible();
		await page.getByRole('textbox', { name: 'Webhook URL' }).fill(url);
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByRole('heading', { name: NAME })).toBeVisible();

		expect(await (await page.request.get(API)).text()).not.toContain(SECRET);

		const row = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: NAME }) });
		await row.getByRole('button', { name: 'Send a test' }).click();
		await expect.poll(() => received.length).toBeGreaterThan(0);
		// "t=<unix seconds>,v1=<HMAC of '<t>.<body>'>", as a receiver would check it.
		const { headers, body } = received[0]!;
		const header = Object.entries(headers).find(([key]) => key.includes('signature'))?.[1];
		const [, at, digest] = /^t=(\d+),v1=([0-9a-f]{64})$/.exec(String(header)) ?? [];
		expect(digest, JSON.stringify(headers)).toBe(createHmac('sha256', SECRET).update(`${at}.${body}`).digest('hex'));

		await row.getByRole('button', { name: 'Delete' }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
		await expect(page.getByRole('heading', { name: NAME })).toBeHidden();
	});
});
