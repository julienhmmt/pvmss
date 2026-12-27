import { beforeAll, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { leaseBanner, leaseLabel, leaseNeedsAttention, newLeaseHint, type VmLease } from './lease';

const expiresAt = '2030-01-10T12:00:00Z';
const grace: VmLease = { expiresAt, stage: 'grace', since: '2030-01-11T12:00:00Z', deletesAt: '2030-01-18T12:00:00Z' };

beforeAll(() => setLocale('en', { reload: false }));

describe('lease', () => {
	it('only warns past the active stage', () => {
		expect(leaseNeedsAttention(undefined)).toBe(false);
		expect(leaseNeedsAttention({ expiresAt, stage: 'active' })).toBe(false);
		expect(leaseNeedsAttention({ expiresAt, stage: 'soon' })).toBe(true);
	});

	it('names the date that matters for each stage', () => {
		expect(leaseLabel({ expiresAt, stage: 'soon' })).toBe('Expires on Jan 10, 2030');
		expect(leaseLabel({ expiresAt, stage: 'last_day' })).toMatch(/^Expires on Jan 10, 2030, \d/);
		expect(leaseLabel({ expiresAt, stage: 'expired' })).toBe('Lease expired on Jan 10, 2030');
		expect(leaseLabel(grace)).toMatch(/^Lease expired\. Deleted after Jan 18, 2030/);
		expect(leaseBanner(grace)).toContain('stopped on Jan 11, 2030');
	});

	it('announces the lease of a new machine only when the cluster has leases', () => {
		const now = Date.parse('2030-01-01T12:00:00Z');
		expect(newLeaseHint(0, 7, now)).toBeNull();
		expect(newLeaseHint(undefined, undefined, now)).toBeNull();
		expect(newLeaseHint(30, 7, now)).toMatch(/Jan 31, 2030.*grace period of 7/);
		expect(newLeaseHint(30, 0, now)).not.toContain('grace');
	});
});
