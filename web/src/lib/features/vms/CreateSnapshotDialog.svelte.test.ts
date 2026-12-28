import { afterEach, describe, expect, it } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { TaskTrayStore } from '#lib/features/tasks/tasks.svelte.js';
import { m } from '#lib/paraglide/messages.js';
import CreateSnapshotDialog from './CreateSnapshotDialog.svelte';
import { snapshotReasonMessage, VmSnapshotsStore, type SnapshotReason, type VmSnapshotCapability } from './snapshots.svelte';
import type { VmStatus } from './list.svelte';

const lvmRaw: SnapshotReason = { code: 'disk_needs_qcow2', disk: 'scsi0', storage: 'san', format: 'raw' };

function render(capability: VmSnapshotCapability | null, status: VmStatus) {
	const store = new VmSnapshotsStore('default', 101, new TaskTrayStore());
	store.capability = capability;
	const target = document.createElement('div');
	document.body.append(target);
	const dialog = mount(CreateSnapshotDialog, { target, props: { open: true, store, status } });
	flushSync();
	const name = document.querySelector<HTMLInputElement>('[data-testid="snapshot-name"]')!;
	name.value = 'before';
	name.dispatchEvent(new Event('input', { bubbles: true }));
	flushSync();
	return {
		dialog,
		text: document.body.textContent ?? '',
		ram: document.querySelector<HTMLInputElement>('[type="checkbox"], [role="checkbox"]')!,
		confirm: document.querySelector<HTMLButtonElement>('[data-testid="snapshot-create-confirm"]')!
	};
}

afterEach(() => {
	document.body.innerHTML = '';
});

describe('CreateSnapshotDialog', () => {
	it.each(['running', 'stopped'] as const)('names the storage once when a %s VM cannot be snapshotted', async (status) => {
		const vmStateReasons = status === 'stopped' ? [{ code: 'vm_not_running' }] : [];
		const { dialog, text, confirm, ram } = render({ canSnapshot: false, canVMState: false, reasons: [lvmRaw], vmStateReasons }, status);
		expect(text.split(snapshotReasonMessage(lvmRaw))).toHaveLength(2);
		expect(text).not.toContain(m['vms.snapshots.createRamHint']());
		expect(confirm.disabled).toBe(true);
		expect(ram.disabled).toBe(true);
		await unmount(dialog);
	});

	it('explains why the RAM state is unavailable and still allows the snapshot', async () => {
		const reason = { code: 'vmstate_storage_unsupported', storage: 'san' };
		const { dialog, text, confirm, ram } = render({ canSnapshot: true, canVMState: false, reasons: [], vmStateReasons: [reason] }, 'running');
		expect(text).toContain(m['vms.snapshots.blockedVmState']({ storage: 'san' }));
		expect(confirm.disabled).toBe(false);
		expect(ram.disabled).toBe(true);
		await unmount(dialog);
	});

	it('allows both when nothing blocks', async () => {
		const { dialog, confirm, ram } = render({ canSnapshot: true, canVMState: true, reasons: [], vmStateReasons: [] }, 'running');
		expect(confirm.disabled).toBe(false);
		expect(ram.disabled).toBe(false);
		await unmount(dialog);
	});
});

describe('snapshotReasonMessage', () => {
	it('translates every server code and falls back on an unknown one', () => {
		expect(snapshotReasonMessage(lvmRaw)).toBe(m['vms.snapshots.blockedNeedsQcow2']({ disk: 'scsi0', storage: 'san', format: 'raw' }));
		expect(snapshotReasonMessage({ code: 'storage_unsupported', disk: 'scsi0', storage: 'lun' })).toBe(m['vms.snapshots.blockedStorage']({ disk: 'scsi0', storage: 'lun' }));
		expect(snapshotReasonMessage({ code: 'vm_not_running' })).toBe(m['vms.snapshots.createRamHint']());
		expect(snapshotReasonMessage({ code: 'cluster_refused' })).toBe(m['vms.snapshots.blockedCluster']());
		expect(snapshotReasonMessage({ code: 'from_a_newer_server' })).toBe(m['vms.snapshots.blockedCluster']());
	});
});
