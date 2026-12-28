import { m } from '#lib/paraglide/messages.js';

/** Hint shown under a storage picker. Nothing when only Proxmox can tell (LVM). */
export function storageSnapshotHint(snapshots: boolean | undefined): string | undefined {
	if (snapshots === undefined) return undefined;
	return snapshots ? m['vms.snapshots.storageYes']() : m['vms.snapshots.storageNo']();
}
