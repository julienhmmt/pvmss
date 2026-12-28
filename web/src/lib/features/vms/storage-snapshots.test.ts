import { describe, expect, it } from 'vitest';
import { m } from '#lib/paraglide/messages.js';
import { storageSnapshotHint } from './storage-snapshots';

describe('storageSnapshotHint', () => {
	it('says what is known and stays silent otherwise', () => {
		expect(storageSnapshotHint(true)).toBe(m['vms.snapshots.storageYes']());
		expect(storageSnapshotHint(false)).toBe(m['vms.snapshots.storageNo']());
		expect(storageSnapshotHint(undefined)).toBeUndefined();
	});
});
