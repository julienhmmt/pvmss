<script lang="ts">
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		open?: boolean;
		poolName: string;
		linked?: boolean;
		deleting: boolean;
		error: string | null;
		onClose: () => void;
		onConfirm: () => void;
	}

	let { linked = false, open = $bindable(false), poolName, deleting, error, onClose, onConfirm }: Props = $props();

	// Pools are always created as "pvmss-<name>" (server PoolPrefix); show the name the admin typed.
	const name = $derived(poolName.replace(/^pvmss-/, ''));
</script>

<!-- Destroys every VM and disk in the pool, so the admin types the name first. -->
<ConfirmDialog
	bind:open
	title={m['admin.pools.deleteTitle']({ name })}
	message={linked ? m['admin.pools.deleteLinked']({ poolName }) : m['admin.pools.deleteConfirm']({ poolName })}
	confirmLabel={deleting ? m['common.deleting']() : m['admin.pools.deletePoolLabel']({ name })}
	cancelLabel={m['common.cancel']()}
	confirming={deleting}
	confirmText={name}
	{error}
	testId="pool-delete-confirm"
	{onConfirm}
	{onClose}
/>
