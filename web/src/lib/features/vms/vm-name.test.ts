import { describe, expect, it } from 'vitest';
import { isValidVmName, normalizeVmName, willLowercaseVmName } from './vm-name';

describe('VM names', () => {
	it('converts capital letters and says so', () => {
		expect(normalizeVmName(' Web-01 ')).toBe('web-01');
		expect(isValidVmName('Web-01')).toBe(true);
		expect(willLowercaseVmName('Web-01')).toBe(true);
		expect(willLowercaseVmName('web-01')).toBe(false);
	});

	it.each(['', 'My VM', 'Web_01', '-Web', 'Web-', 'A'.repeat(64)])('still refuses "%s"', (name) => {
		expect(isValidVmName(name)).toBe(false);
		expect(willLowercaseVmName(name)).toBe(false);
	});
});
