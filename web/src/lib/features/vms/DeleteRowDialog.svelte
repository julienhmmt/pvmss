<script lang="ts">
	/**
	 * Confirmation for deleting a machine straight from the list. Same two
	 * steps as the detail page's DeleteVmDialog: a running VM is refused by
	 * the server (vm_running) and needs a second, explicit force-stop confirm.
	 */
	import { getVmListContext, type VmListItem } from './list.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		/** The machine to delete; null keeps the dialog closed. */
		machine: VmListItem | null;
	}

	let { machine = $bindable(null) }: Props = $props();

	const store = getVmListContext();
	const toast = getToastContext();

	let needsForceStop = $state(false);
	let inFlight = $state(false);
	let error = $state<string | null>(null);

	const open = $derived(machine !== null);

	function close(): void {
		machine = null;
		needsForceStop = false;
		error = null;
	}

	async function confirm(): Promise<void> {
		if (machine === null || inFlight) return;
		const target = machine;
		inFlight = true;
		error = null;
		const result = await store.deleteRow(target.cluster, target.vmid, needsForceStop);
		inFlight = false;
		if (result.ok) {
			toast.success(m['toast.vmDeleted']({ name: target.name }));
			close();
		} else if (result.code === 'vm_running' && !needsForceStop) {
			needsForceStop = true;
		} else {
			error = result.error ?? null;
			toast.error(m['toast.vmDeleteFailed']({ error: result.error ?? '' }));
		}
	}
</script>

<Dialog {open} labelledBy="delete-row-title" onClose={close}>
	<h2 id="delete-row-title" class="mb-4 text-lg font-semibold">
		{m['vms.deleteDialogTitle']({ name: machine?.name ?? '' })}
	</h2>

	{#if needsForceStop}
		<p class="mb-4 text-sm text-destructive" data-testid="vm-row-delete-running-warning">{m['vms.deleteDialogRunningWarning']()}</p>
		<p class="mb-4 text-sm text-muted-foreground">{m['vms.deleteDialogForceConfirm']()}</p>
	{:else}
		<p class="mb-4 text-sm text-muted-foreground">{m['vms.deleteDialogConfirm']()}</p>
	{/if}

	{#if error}
		<Alert class="mb-4" data-testid="vm-row-delete-error">{error}</Alert>
	{/if}

	<div class="flex justify-end gap-2">
		<Button variant="ghost" onclick={close} data-testid="vm-row-delete-cancel">{m['common.cancel']()}</Button>
		<Button variant="destructive" disabled={inFlight} onclick={confirm} data-testid="vm-row-delete-confirm">
			{#if inFlight}
				{m['common.deleting']()}
			{:else if needsForceStop}
				{m['vms.deleteDialogForceStopAndDelete']()}
			{:else}
				{m['common.deletePermanently']()}
			{/if}
		</Button>
	</div>
</Dialog>
