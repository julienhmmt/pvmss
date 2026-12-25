import { afterEach, describe, expect, it, vi } from 'vitest';
import { handleAccepted, type PostSubmitDeps } from './post-submit';
import { TaskTrayStore } from '#lib/features/tasks/tasks.svelte.js';
import { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import type { VmCreateAccepted } from './create.svelte';
import { isRecentlyDeletedVm, markVmDeleted } from '#lib/features/vms/recently-deleted.js';
import { m } from '#lib/paraglide/messages.js';


function accepted(): VmCreateAccepted {
	return { cluster: 'default', vmid: 101, name: 'web-01', node: 'pve', upid: 'UPID:pve:1' };
}

function deps(): PostSubmitDeps & { toast: ToastRegion } {
	return { tray: new TaskTrayStore(), toast: new ToastRegion() };
}

afterEach(() => vi.unstubAllGlobals());

describe('handleAccepted', () => {
	it.each(['running', 'stopped'] as const)('passes the expected %s status to task-completion listeners', async (expectedStatus) => {
		const d: PostSubmitDeps = deps();
		await handleAccepted({ ...accepted(), expectedStatus }, d);
		expect(d.tray.tasks[0]?.expectedStatus).toBe(expectedStatus);
		d.tray.destroy();
	});

	it('tracks the task and shows the queued toast', async () => {
		const d = deps();
		const trackSpy = vi.spyOn(d.tray, 'track');
		const infoSpy = vi.spyOn(d.toast, 'info');

		await handleAccepted(accepted(), d);

		expect(trackSpy).toHaveBeenCalledTimes(1);
		expect(infoSpy).toHaveBeenCalled();
	});

	it('toasts post-clone warnings as warnings', async () => {
		const d = deps();
		const warningSpy = vi.spyOn(d.toast, 'warning');

		await handleAccepted({ ...accepted(), warnings: ['extra disk 2 could not be added; the VM was left stopped'] }, d);

		expect(warningSpy).toHaveBeenCalledWith(m['toast.vmCreateExtraDiskWarning']({ name: 'web-01', index: 2 }));
		expect(d.toast.items.some((item) => item.variant === 'warning')).toBe(true);
	});

	it.each([
		['the pvmss tag could not be set; the VM was left stopped', m['toast.vmCreateTagWarning']],
		['the hardware settings could not be applied', m['toast.vmCreateHardwareWarning']],
		['the disk could not be resized', m['toast.vmCreateResizeWarning']],
		['the login could not be applied; the VM was left stopped', m['toast.vmCreateLoginWarning']],
		['the network address could not be applied; the VM was left stopped', m['toast.vmCreateAddressWarning']],
		['the VM could not be started; the VM was left stopped', m['toast.vmCreateStartWarning']]
	] as const)('translates "%s"', async (warning, message) => {
		const d = deps();
		const warningSpy = vi.spyOn(d.toast, 'warning');

		await handleAccepted({ ...accepted(), warnings: [warning] }, d);

		expect(warningSpy).toHaveBeenCalledWith(message({ name: 'web-01' }));
	});

	it('un-hides a reused VMID that this tab just deleted', async () => {
		markVmDeleted('default', 101);
		await handleAccepted(accepted(), deps());
		expect(isRecentlyDeletedVm('default', 101)).toBe(false);
	});
});
