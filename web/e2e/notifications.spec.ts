import { createServer, type IncomingHttpHeaders, type Server } from 'node:http';
import { createHmac } from 'node:crypto';
import { networkInterfaces } from 'node:os';
import { test, expect } from '@playwright/test';
import { setPolicy, signInAdmin, signInAlice } from './support/auth';
import { csrfHeaders } from './support/csrf';

// PVMSS never calls loopback or documentation addresses, so the receiver listens
// on a private address of this host (present in the Docker suite and on a LAN).
const address = Object.values(networkInterfaces())
	.flat()
	.find((a) => a && !a.internal && a.family === 'IPv4' && /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(a.address))?.address;

const secret = 'e2e-webhook-signing-secret';

test.describe('Webhooks', () => {
	let receiver: Server;
	const received: { headers: IncomingHttpHeaders; body: string }[] = [];

	test.afterAll(() => {
		receiver?.close();
	});

	test('an administrator adds a webhook, tests it and gets quota requests', async ({ page }) => {
		test.skip(address === undefined, 'no private IPv4 address to receive on');
		receiver = createServer((request, response) => {
			let body = '';
			request.on('data', (chunk) => (body += chunk));
			request.on('end', () => {
				received.push({ headers: request.headers, body });
				response.end();
			});
		});
		await new Promise<void>((resolve) => receiver.listen(0, address, resolve));
		const { port } = receiver.address() as { port: number };

		await signInAdmin(page.request);
		await page.goto('/admin/settings');
		await page.getByRole('tab', { name: 'Notifications' }).click();
		await page.getByRole('button', { name: 'Add a webhook' }).click();
		await page.getByLabel('Name').fill('e2e receiver');
		await page.getByRole('checkbox', { name: 'Send notifications' }).check();
		await page.getByLabel('Webhook URL').fill(`http://${address}:${port}/hook`);
		await page.getByLabel('Signing secret').fill(secret);
		await page.getByRole('checkbox', { name: 'New quota request' }).check();
		await page.getByRole('checkbox', { name: 'Allow private network addresses' }).last().check();
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByRole('heading', { name: 'e2e receiver' })).toBeVisible();

		await page.getByRole('button', { name: 'Send a test' }).click();
		await expect.poll(() => received.length).toBe(1);

		await setPolicy(page.request, { quota: { maxVmPerUser: 10 } });
		await signInAlice(page.request);
		const asked = await page.request.post('/api/v1/quota-requests', {
			headers: await csrfHeaders(page.request),
			data: { requestedQuota: 20, reason: 'e2e webhook' }
		});
		expect(asked.ok(), await asked.text()).toBe(true);
		await expect.poll(() => received.length, { timeout: 30_000 }).toBe(2);

		const delivery = received[1]!;
		expect(delivery.body).toContain('e2e webhook');
		const [, timestamp, signature] = /^t=(\d+),v1=([0-9a-f]+)$/.exec(delivery.headers['x-pvmss-signature'] as string)!;
		expect(signature).toBe(createHmac('sha256', secret).update(`${timestamp}.${delivery.body}`).digest('hex'));

		// Leave no pending request or limit behind for the specs that follow.
		const { id } = (await asked.json()) as { id: number };
		await signInAdmin(page.request);
		const denied = await page.request.post(`/api/v1/admin/quota-requests/${id}/deny`, {
			headers: await csrfHeaders(page.request),
			data: { comment: 'e2e cleanup' }
		});
		expect(denied.ok(), await denied.text()).toBe(true);
		await setPolicy(page.request, { quota: { maxVmPerUser: -1 } });
	});

	test('a loopback address is refused', async ({ page }) => {
		await signInAdmin(page.request);
		const response = await page.request.post('/api/v1/admin/notifications/webhooks', {
			headers: await csrfHeaders(page.request),
			data: { name: 'loopback', enabled: true, format: 'json', url: 'http://127.0.0.1:1/x', secret, allowPrivate: true, events: ['quota.requested'] }
		});
		expect(response.status()).toBe(400);
	});
});

test.describe('Email', () => {
	test('an administrator saves the relay and a user sets an address', async ({ page }) => {
		await signInAdmin(page.request);
		await page.goto('/admin/settings');
		await page.getByRole('tab', { name: 'Notifications' }).click();
		await page.getByRole('button', { name: 'Configure' }).click();
		await page.getByLabel('SMTP server').fill('smtp.example.org');
		await page.getByLabel(/^Port/).fill('587');
		await page.getByLabel('Sender email').fill('pvmss@example.org');
		await page.getByLabel('Administrator email or distribution list').fill('ops@example.org');
		await page.getByRole('button', { name: 'Save' }).click();
		await expect(page.getByTestId('smtp-summary')).toContainText('smtp.example.org:587');

		await signInAlice(page.request);
		await page.goto('/profile');
		await page.getByLabel('Notification address').fill('alice@example.org');
		await page.getByRole('button', { name: 'Save' }).last().click();
		await page.reload();
		await expect(page.getByLabel('Notification address')).toHaveValue('alice@example.org');
	});
});
