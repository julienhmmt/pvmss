import { get } from '#lib/shared/api/client.js';
import { m } from '#lib/paraglide/messages.js';
import type { AppNotification } from '#lib/features/notifications/notifications.svelte.js';

/** One clone followed by the server (GET /api/v1/vm-creations). It survives a
 *  closed page and a reload. */
export interface VmCreation {
	id: number;
	cluster: string;
	vmid: number;
	name: string;
	upid: string;
	kind: 'vm_create' | 'vm_clone';
	status: 'running' | 'done' | 'failed' | 'interrupted';
	/** Steps that failed after the clone; the VM still exists. */
	warnings: string[];
	error?: string;
	createdAt: string;
	finishedAt?: string;
}

/** The caller's own clones: running ones, and those that ended in the last days. */
export async function fetchCreations(): Promise<VmCreation[]> {
	return (await get<{ items: VmCreation[] }>('/api/v1/vm-creations')).items;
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

/** Whether a failed step kept the machine from starting. */
export function leftStopped(creation: VmCreation): boolean {
	return creation.warnings.some((warning) => warning.endsWith('the VM was left stopped'));
}

function outcome(creation: VmCreation): Pick<AppNotification, 'kind' | 'message'> {
	const { name, warnings } = creation;
	if (creation.status === 'interrupted') return { kind: 'error', message: m['task.creationInterrupted']({ name }) };
	if (creation.status === 'failed') {
		return { kind: 'error', message: `${m['task.subjectVm']()} "${name}" ${m['task.failureCreationFailed']()}: ${creation.error ?? m['task.unknownError']()}` };
	}
	if (warnings.length > 0) {
		return { kind: 'warning', message: warnings.map((warning) => createWarningMessage(warning, name)).join(' ') };
	}
	return { kind: 'success', message: `${m['task.subjectVm']()} "${name}" ${m['task.successCreated']()}` };
}

/** The outcome of a clone, as shown in a toast and in the bell; null while it
 *  runs. The id is stable, so the bell lists it once. */
export function creationNotification(creation: VmCreation): AppNotification | null {
	if (creation.status === 'running') return null;
	return { id: `creation-${creation.id}`, at: creation.finishedAt ?? creation.createdAt, ...outcome(creation) };
}
