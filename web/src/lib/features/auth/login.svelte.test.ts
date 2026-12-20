import { afterEach, describe, expect, it, vi } from 'vitest';
import { LoginForm, oidcErrorMessage } from './login.svelte';
import { m } from '#lib/paraglide/messages.js';

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

describe('LoginForm', () => {
	afterEach(() => vi.unstubAllGlobals());

	it('loads clusters and submits the selected cluster', async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValueOnce(jsonResponse(200, [{ name: 'default', displayName: 'prod-pve' }, { name: 'secondary', displayName: 'dr-pve' }]))
			.mockResolvedValueOnce(jsonResponse(200, { username: 'alice@pve', pool: 'pool-alice', isAdmin: false, cluster: 'secondary', clusterDisplayName: 'dr-pve' }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		await form.loadClusters();
		form.cluster = 'secondary';
		form.username = 'alice';
		form.password = 'pvmss-alice';
		const principal = await form.submit();
		expect(principal?.cluster).toBe('secondary');
		const init = fetchMock.mock.calls[1]?.[1] as RequestInit | undefined;
		expect((JSON.parse(init?.body as string) as { cluster: string }).cluster).toBe('secondary');
	});

	it('flags a disabled account instead of showing a credentials error', async () => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(jsonResponse(403, { code: 'account_disabled', message: 'this account is disabled' })));
		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'pvmss-alice';
		expect(await form.submit()).toBeNull();
		expect(form.accountDisabled).toBe(true);
	});

	it.each(['pve', 'local'] as const)('shows localized retry guidance when %s sign-in is rate limited', async (provider) => {
		vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(jsonResponse(429, { code: 'rate_limited', message: 'slow down', retryAfterSeconds: 30 })));
		const form = new LoginForm();
		form.provider = provider;

		expect(await form.submit()).toBeNull();
		expect(form.error).toBe(m['error.rate_limited']());
		expect(form.loading).toBe(false);
	});

	it('sends a bare username with the default pve realm', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(jsonResponse(200, { username: 'alice@pve', pool: 'pool-alice', isAdmin: false, cluster: '', clusterDisplayName: '' }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'pvmss-alice';
		await form.submit();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit | undefined;
		const body = JSON.parse(init?.body as string) as { username: string; realm: string };
		expect(body.username).toBe('alice');
		expect(body.realm).toBe('pve');
	});

	it('sends the selected pam realm', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(jsonResponse(200, { username: 'root@pam', pool: '', isAdmin: true, cluster: '', clusterDisplayName: '' }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'root';
		form.realm = 'pam';
		form.password = 'root-password';
		await form.submit();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit | undefined;
		const body = JSON.parse(init?.body as string) as { username: string; realm: string };
		expect(body.username).toBe('root');
		expect(body.realm).toBe('pam');
	});

	it('suffixes a directory realm and falls back to pve when the list fails', async () => {
		const fetchMock = vi.fn().mockResolvedValue(new Response('{}', { status: 503 }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		await form.loadRealms();
		expect(form.realms).toEqual([{ name: 'pve', type: 'pve' }]);

		form.username = 'sam';
		form.realm = 'corp';
		form.password = 'secret';
		await form.submit();

		const [, init] = fetchMock.mock.calls[1] as [string, RequestInit];
		expect(JSON.parse(init.body as string)).toEqual({ username: 'sam@corp', password: 'secret' });
	});

	it('restores the realm chosen last time on that cluster', async () => {
		const list = [{ name: 'corp', type: 'ad' }, { name: 'pve', type: 'pve' }];
		vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(jsonResponse(200, list))));
		const form = new LoginForm();
		form.cluster = 'east';
		await form.loadRealms();
		expect(form.realm).toBe('pve');
		form.selectRealm('corp');

		const next = new LoginForm();
		next.cluster = 'east';
		await next.loadRealms();
		expect(next.realm).toBe('corp');
		localStorage.clear();
	});

	describe('sign-in methods', () => {
		const list = [
			{ name: 'corp', type: 'ad' },
			{ name: 'pam', type: 'pam' },
			{ name: 'pve', type: 'pve' }
		];

		async function loaded(restore = true): Promise<LoginForm> {
			vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(jsonResponse(200, list))));
			const form = new LoginForm();
			form.cluster = 'east';
			await form.loadRealms(restore);
			return form;
		}

		afterEach(() => localStorage.clear());

		it('splits Proxmox accounts from directories and defaults to @pve', async () => {
			const form = await loaded();
			expect(form.method).toBe('proxmox');
			expect(form.realm).toBe('pve');
			expect(form.proxmoxRealms.map((r) => r.name)).toEqual(['pam', 'pve']);
			expect(form.directoryRealms.map((r) => r.name)).toEqual(['corp']);
			form.username = 'alice';
			expect(form.accountPreview).toBe('alice@pve');
		});

		it('moves to the directory realm and back', async () => {
			const form = await loaded();
			form.setMethod('directory');
			expect(form.realm).toBe('corp');
			form.username = 'sam';
			expect(form.accountPreview).toBe('sam@corp');
			form.setMethod('proxmox');
			expect(form.realm).toBe('pve');
		});

		it('keeps the admin page on a local account until a directory is chosen', async () => {
			const form = new LoginForm();
			form.setMethod('local');
			vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(jsonResponse(200, list))));
			form.cluster = 'east';
			await form.loadRealms(false);
			expect(form.method).toBe('local');
			form.setMethod('directory');
			await form.loadRealms(false);
			expect(form.method).toBe('directory');
			expect(form.realm).toBe('corp');
		});

		it('reopens on the directory a user chose last time', async () => {
			const first = await loaded();
			first.setMethod('directory');
			first.selectRealm('corp');
			const next = await loaded();
			expect(next.method).toBe('directory');
		});
	});

	it('does not send a realm when the user already typed one', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(jsonResponse(200, { username: 'alice@pam', pool: 'pool-alice', isAdmin: false, cluster: '', clusterDisplayName: '' }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'alice@pam';
		form.password = 'pvmss-alice';
		await form.submit();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit | undefined;
		const body = JSON.parse(init?.body as string) as { username: string; realm?: string };
		expect(body.username).toBe('alice@pam');
		expect(body.realm).toBeUndefined();
	});

	it('translates a server invalid_credentials error instead of showing the raw English message', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(
			jsonResponse(401, { code: 'invalid_credentials', message: 'invalid credentials' })
		);
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'wrong';
		const principal = await form.submit();
		expect(principal).toBeNull();
		expect(form.error).toBe(m['login.error.invalidCredentials']());
		expect(form.error).not.toBe('invalid credentials');
	});

	it('translates a cluster_unavailable error', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(
			jsonResponse(503, { code: 'cluster_unavailable', message: 'cluster is unavailable' })
		);
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'pvmss-alice';
		const principal = await form.submit();
		expect(principal).toBeNull();
		expect(form.error).toBe(m['login.error.clusterUnavailable']());
		expect(form.error).not.toBe('cluster is unavailable');
	});

	it('refuses PVE login when the cluster is disabled without calling the server', async () => {
		const fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.setPveDisabled(true);
		form.username = 'alice';
		form.password = 'pvmss-alice';
		const principal = await form.submit();
		expect(principal).toBeNull();
		expect(form.error).toBe(m['login.error.clusterUnavailable']());
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('allows local admin login even when PVE login is disabled', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(
			jsonResponse(200, { username: 'admin', displayName: 'admin', isAdmin: true, cluster: '', clusterDisplayName: '', provider: 'bootstrap', isOwner: true })
		);
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.setPveDisabled(true);
		form.provider = 'local';
		form.password = 'admin-password';
		const principal = await form.submit();
		expect(principal?.isAdmin).toBe(true);
		expect(form.error).toBeNull();
	});

	it('sends the optional local account username', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(
			jsonResponse(200, { username: 'albert', displayName: 'albert', isAdmin: true, cluster: '', clusterDisplayName: '', provider: 'local', isOwner: false })
		);
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.provider = 'local';
		form.localUsername = 'albert';
		form.password = 'albert-password';
		await form.submit();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit | undefined;
		const body = JSON.parse(init?.body as string) as { username?: string };
		expect(body.username).toBe('albert');
	});

	it('omits the username so the server falls back to the bootstrap admin', async () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(
			jsonResponse(200, { username: 'admin', displayName: 'admin', isAdmin: true, cluster: '', clusterDisplayName: '', provider: 'bootstrap', isOwner: true })
		);
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.provider = 'local';
		form.password = 'admin-password';
		await form.submit();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit | undefined;
		const body = JSON.parse(init?.body as string) as { username?: string };
		expect(body.username).toBeUndefined();
	});

	it('builds the SSO url only for a cluster with a realm', () => {
		const form = new LoginForm();
		form.clusters = [{ name: 'a', displayName: 'A', oidcRealm: 'zitadel' }, { name: 'b', displayName: 'B', oidcRealm: '' }];
		form.cluster = 'a';
		expect(form.ssoUrl('/vms/1')).toBe('/api/v1/auth/oidc/start?cluster=a&next=%2Fvms%2F1');
		expect(form.ssoUrl(null)).toBe('/api/v1/auth/oidc/start?cluster=a');
		form.cluster = 'b';
		expect(form.ssoUrl('/x')).toBeNull();
	});

	it('translates SSO callback reasons', () => {
		expect(oidcErrorMessage('oidc_cancelled')).toBe(m['login.sso.error.cancelled']());
		expect(oidcErrorMessage('cluster_unavailable')).toBe(m['login.error.clusterUnavailable']());
		expect(oidcErrorMessage('whatever')).toBe(m['login.sso.error.generic']());
	});

	it('rotates the challenge on retry and sends only the code and challenge', async () => {
		const fetchMock = vi.fn()
			.mockResolvedValueOnce(jsonResponse(202, { challengeId: 'first' }))
			.mockResolvedValueOnce(jsonResponse(202, { challengeId: 'second' }))
			.mockResolvedValueOnce(jsonResponse(200, { username: 'alice@pve' }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'secret';
		expect(await form.submit()).toBeNull();
		expect(form.password).toBe('');
		form.code = '000000';
		expect(await form.submit()).toBeNull();
		expect(form.code).toBe('');
		expect(form.error).toBeTruthy();
		form.code = '012345';
		expect((await form.submit())?.username).toBe('alice@pve');
		expect(fetchMock.mock.calls[2]?.[1]).toMatchObject({ body: JSON.stringify({ challengeId: 'second', code: '012345' }) });
	});

	it('cancels the challenge and clears the code', () => {
		const fetchMock = vi.fn().mockResolvedValueOnce(new Response(null, { status: 204 }));
		vi.stubGlobal('fetch', fetchMock);
		const form = new LoginForm();
		form.challengeId = 'pending';
		form.code = '012345';
		form.cancelChallenge();
		expect(form.challengeId).toBe('');
		expect(form.code).toBe('');
		expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ body: JSON.stringify({ challengeId: 'pending', cancel: true }) });
	});
});
