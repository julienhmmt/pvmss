import { describe, expect, it } from 'vitest';
import { adminTemplateFixture } from '../../../test/admin-template-fixture';
import { formatMemory, isDescriptionClipped, sortTemplates, templateVCPUs, templateWarnings } from './template-view';

describe('isDescriptionClipped', () => {
	it('is false for a short description the row shows whole', () => {
		expect(isDescriptionClipped('Debian 12 cloud image')).toBe(false);
	});

	it('is true for a description long enough to be clipped in the row', () => {
		expect(isDescriptionClipped('x'.repeat(200))).toBe(true);
	});

	it('ignores surrounding whitespace', () => {
		expect(isDescriptionClipped(`   ${'x'.repeat(10)}   `)).toBe(false);
	});
});

describe('templateWarnings', () => {
	it('is empty for a healthy template', () => {
		expect(templateWarnings(adminTemplateFixture())).toEqual([]);
	});

	it('flags each health problem', () => {
		const tmpl = adminTemplateFixture({ diskStorageApproved: false, description: '  ', agent: false });
		expect(templateWarnings(tmpl)).toEqual(['storage', 'description', 'agent']);
	});

	it('gives no warnings to a missing or unreadable template', () => {
		expect(templateWarnings(adminTemplateFixture({ missing: true, agent: false }))).toEqual([]);
		expect(templateWarnings(adminTemplateFixture({ diskUnreadable: true, diskStorageApproved: false }))).toEqual([]);
	});
});

describe('formatMemory and vCPU count', () => {
	it('formats MB below 1 GB and GB above it', () => {
		expect(formatMemory(512)).toBe('512 MB');
		expect(formatMemory(2048)).toBe('2 GB');
		expect(formatMemory(1536)).toBe('1.5 GB');
	});

	it('multiplies sockets by cores', () => {
		expect(templateVCPUs(adminTemplateFixture({ sockets: 2, cores: 4 }))).toBe(8);
	});
});

describe('sortTemplates', () => {
	it('sorts by memory and reverses for desc', () => {
		const rows = [adminTemplateFixture({ vmid: 1, memoryMB: 4096 }), adminTemplateFixture({ vmid: 2, memoryMB: 512 })];
		expect(sortTemplates(rows, 'memory', 'asc').map((t) => t.vmid)).toEqual([2, 1]);
		expect(sortTemplates(rows, 'memory', 'desc').map((t) => t.vmid)).toEqual([1, 2]);
	});
});
