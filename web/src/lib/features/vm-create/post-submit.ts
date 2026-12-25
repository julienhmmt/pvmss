import { goto } from '$app/navigation';
import { resolve } from '$app/paths';
import { m } from '#lib/paraglide/messages.js';
import type { TaskTrayStore } from '#lib/features/tasks/tasks.svelte.js';
import type { ToastRegion } from '#lib/shared/ui/toast.svelte.js';
import type { VmCreateAccepted } from './create.svelte';
import { unmarkVmDeleted } from '#lib/features/vms/recently-deleted.js';

/** Dependencies the post-submit helper needs from its caller. Grouped so
 *  the signature stays stable as new side-effects are added. */
export interface PostSubmitDeps {
	tray: TaskTrayStore;
	toast: ToastRegion;
}

/** Fixed post-clone warnings (server/internal/vm/create_dispatch.go). */
const FIXED_WARNINGS: Partial<Record<string, (params: { name: string }) => string>> = {
	'the pvmss tag could not be set; the VM was left stopped': m['toast.vmCreateTagWarning'],
	'the hardware settings could not be applied': m['toast.vmCreateHardwareWarning'],
	'the disk could not be resized': m['toast.vmCreateResizeWarning'],
	'the login could not be applied; the VM was left stopped': m['toast.vmCreateLoginWarning'],
	'the network address could not be applied; the VM was left stopped': m['toast.vmCreateAddressWarning'],
	'the VM could not be started; the VM was left stopped': m['toast.vmCreateStartWarning']
};

/** Translates a post-clone warning. The fallback stays generic rather than
 *  echoing raw English server text. */
export function createWarningMessage(warning: string, name: string): string {
	const match = warning.match(/^extra disk (\d+) could not be added; the VM was left stopped$/);
	if (match !== null) return m['toast.vmCreateExtraDiskWarning']({ name, index: Number(match[1] ?? '0') });
	return (FIXED_WARNINGS[warning] ?? m['toast.vmCreatePartialWarning'])({ name });
}

/**
 * Shared post-submit handling for both creation wizards: register the task,
 * surface queued and post-clone warning toasts, then return to the machine
 * list. Sharing this path keeps the detailed wizard inside the no-duplicate
 * safety net.
 */
export async function handleAccepted(accepted: VmCreateAccepted, deps: PostSubmitDeps): Promise<void> {
	unmarkVmDeleted(accepted.cluster, accepted.vmid);
	deps.tray.track({
		upid: accepted.upid,
		kind: 'vm_create',
		vmid: accepted.vmid,
		name: accepted.name,
		cluster: accepted.cluster,
		...(accepted.expectedStatus !== undefined && { expectedStatus: accepted.expectedStatus })
	});
	deps.toast.info(m['toast.vmCreateQueued']({ name: accepted.name }));
	for (const warning of accepted.warnings ?? []) {
		deps.toast.warning(createWarningMessage(warning, accepted.name));
	}
	await goto(resolve('/vms'));
}
