import { describe, it, expect } from 'vitest';
import { compactBytes, formatBytes, formatGB, formatMB, usagePercent } from './format-bytes';
import { setLocale } from '#lib/paraglide/runtime.js';

describe('sizes in French', () => {
	it('uses octets and a decimal comma everywhere', async () => {
		await setLocale('fr', { reload: false });
		try {
			expect([formatBytes(1.5 * 1024 ** 3), compactBytes(8 * 1024 ** 3), formatGB(20), formatMB(512)]).toEqual(['1,5 Go', '8 Go', '20 Go', '512 Mo']);
		} finally {
			await setLocale('en', { reload: false });
		}
	});
});

describe('formatBytes', () => {
	it('formats zero bytes', () => {
		expect(formatBytes(0)).toBe('0.0 B');
	});

	it('formats bytes without converting when smaller than a KB', () => {
		expect(formatBytes(512)).toBe('512.0 B');
	});

	it('formats KB', () => {
		expect(formatBytes(1536)).toBe('1.5 KB');
	});

	it('formats MB', () => {
		expect(formatBytes(1048576)).toBe('1.0 MB');
	});

	it('formats GB', () => {
		expect(formatBytes(2147483648)).toBe('2.0 GB');
	});

	it('formats TB', () => {
		expect(formatBytes(1099511627776)).toBe('1.0 TB');
	});
});

describe('usagePercent', () => {
	it('rounds, caps at 100, and treats a zero total as 0', () => {
		expect(usagePercent(1, 3)).toBe(33);
		expect(usagePercent(5, 4)).toBe(100);
		expect(usagePercent(5, 0)).toBe(0);
	});
});
