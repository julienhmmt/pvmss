<script lang="ts">
	import { untrack } from 'svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		open?: boolean;
		saving: boolean;
		error: string | null;
		onClose: () => void;
		onCreate: (name: string, comment: string) => Promise<void>;
	}

	let { open = $bindable(false), saving, error, onClose, onCreate }: Props = $props();
	let name = $state('');
	let comment = $state('');

	$effect(() => {
		if (open) {
			untrack(() => {
				name = '';
				comment = '';
			});
		}
	});

	async function submit(): Promise<void> {
		await onCreate(name, comment);
	}
</script>

<Dialog bind:open placement="side" size="md" labelledBy="create-pool-title" {onClose}>
	<h2 id="create-pool-title" class="mb-4 text-lg font-semibold">{m['admin.pools.createTitle']()}</h2>
	<form class="space-y-4" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
		<FormField
			label={m['admin.pools.userName']()}
			required
			hint={m['admin.pools.nameHint']()}
			error={error}
		>
			{#snippet children({ id, describedBy, invalid })}
				<TextField
					{id}
					{describedBy}
					{invalid}
					type="text"
					pattern="[a-z0-9]+(-[a-z0-9]+)*"
					maxLength={32}
					required
					autocomplete="off"
					bind:value={name}
				/>
			{/snippet}
		</FormField>
		<FormField label={m['admin.pools.comment']()}>
			{#snippet children({ id, describedBy, invalid })}
				<TextField {id} {describedBy} {invalid} type="text" bind:value={comment} />
			{/snippet}
		</FormField>
		<div class="flex justify-end gap-2 pt-2">
			<Button variant="secondary" onclick={onClose}>{m['common.cancel']()}</Button>
			<Button type="submit" disabled={saving}>
				{saving ? m['common.creating']() : m['admin.pools.createPool']()}
			</Button>
		</div>
	</form>
</Dialog>
