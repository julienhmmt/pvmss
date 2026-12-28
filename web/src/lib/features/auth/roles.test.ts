import { expect, it } from 'vitest';
import { canVisit } from './roles.js';

it('filters direct links and saved destinations after a role change', () => {
	for (const role of ['operator', 'auditor'] as const) {
		expect(canVisit(role, '/vms/create/?cluster=one')).toBe(false);
		expect(canVisit(role, '/admin/vms/one/100')).toBe(true);
	}
	expect(canVisit('operator', '/admin/settings?tab=accounts')).toBe(false);
	expect(canVisit('operator', '/admin/templates')).toBe(true);
	expect(canVisit('operator', '/admin/cloud-images')).toBe(false);
	expect(canVisit('operator', '/admin/announcements')).toBe(false);
	expect(canVisit('auditor', '/admin/announcements')).toBe(true);
	expect(canVisit('auditor', '/admin/cloud-images')).toBe(true);
	expect(canVisit('auditor', '/admin/cloud-images/new')).toBe(false);
	expect(canVisit('operator', '/vms/one/100/console')).toBe(true);
	expect(canVisit('auditor', '/vms/one/100/console?type=serial')).toBe(false);
	expect(canVisit('admin', '/admin/settings')).toBe(true);
	expect(canVisit(undefined, '/vms/create')).toBe(true);
});
