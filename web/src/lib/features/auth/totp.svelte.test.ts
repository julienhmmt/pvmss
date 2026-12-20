import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { LoginForm } from './login.svelte';
import { LOGIN_CODE_PATTERN, newTotpSecret, totpUri } from './totp.js';

const reply = (status: number, body?: object): Response =>
	new Response(body ? JSON.stringify(body) : null, { status });

describe('TOTP enrollment', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => vi.unstubAllGlobals());

	it('builds the secret and URI the server expects', () => {
		expect(newTotpSecret()).toMatch(/^[A-Z2-7]{32}$/);
		expect(totpUri('a b@pve', 'S')).toBe('otpauth://totp/PVMSS:a%20b%40pve?secret=S&period=30&digits=6&algorithm=SHA1&issuer=PVMSS');
	});

	it('accepts a TOTP code or a recovery key at sign-in', () => {
		const pattern = new RegExp(`^(?:${LOGIN_CODE_PATTERN})$`, 'v');
		expect(pattern.test('012345')).toBe(true);
		expect(pattern.test(' 1A2B-3c4d-5e6f-7a8b ')).toBe(true);
		expect(pattern.test('1a2b3c4d5e6f7a8b')).toBe(false);
	});

	it('enrolls after totp_required, keeping the QR code on a mistyped code', async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValueOnce(reply(401, { code: 'totp_required', message: 'x' }))
			.mockResolvedValueOnce(reply(400, { code: 'totp_invalid_code', message: 'x' }))
			.mockResolvedValueOnce(reply(200, { recoveryKeys: ['1a2b-3c4d-5e6f-7a8b'] }));
		vi.stubGlobal('fetch', fetchMock);

		const form = new LoginForm();
		form.username = 'alice';
		form.password = 'pvmss-alice';

		await form.submit();
		const secret = form.enrollSecret;
		expect(secret).toHaveLength(32);

		form.code = '000000';
		await form.submit();
		expect(form.enrollSecret).toBe(secret);

		form.code = '123456';
		await form.submit();
		expect(fetchMock.mock.calls[2]![0]).toBe('/api/v1/auth/totp/enroll');
		expect(form.enrollSecret).toBe('');
		expect(form.password).toBe('');
		expect(form.notice).toContain('TOTP is set up');
		expect(form.recoveryKeys).toEqual(['1a2b-3c4d-5e6f-7a8b']);
	});
});
