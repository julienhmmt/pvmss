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

/**
 * Shared post-submit handling for both creation wizards: register the task,
 * say it started, then return to the machine list. The task tray reports the
 * outcome and its warnings. Sharing this path keeps the detailed wizard inside the no-duplicate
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
		...(accepted.creationId !== undefined && { creationId: accepted.creationId }),
		...(accepted.expectedStatus !== undefined && { expectedStatus: accepted.expectedStatus })
	});
	deps.toast.info(m['toast.vmCreateQueued']({ name: accepted.name }));
	await goto(resolve('/vms'));
}
