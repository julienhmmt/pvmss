<script lang="ts">
	/** Edits the template itself, in Proxmox. */
	import type { AdminTemplate, AdminTemplatePatch } from './admin-catalog.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import Button from '#lib/shared/ui/Button.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Textarea from '#lib/shared/ui/Textarea.svelte';
	import { TEMPLATE_DESCRIPTION_MAX } from './template-view';

	interface Props {
		template: AdminTemplate;
		saving: boolean;
		onClose: () => void;
		onSave: (patch: AdminTemplatePatch) => void;
	}

	let { template, saving, onClose, onSave }: Props = $props();
	// This form intentionally captures the server snapshot when the keyed form mounts.
	// svelte-ignore state_referenced_locally
	const initial = template;
	let name = $state(initial.name);
	let description = $state(initial.description.trim());
	let sockets = $state<string | number>(initial.sockets);
	let cores = $state<string | number>(initial.cores);
	let memoryMB = $state<string | number>(initial.memoryMB);

	function save(event: SubmitEvent): void {
		event.preventDefault();
		onSave({ name: name.trim(), description, sockets: Number(sockets), cores: Number(cores), memoryMB: Number(memoryMB) });
	}
</script>

<h3 class="text-sm font-semibold">{m['admin.templates.editTitle']({ vmid: template.vmid })}</h3>
<p class="mt-1 text-sm text-muted-foreground">{m['admin.templates.editHint']()}</p>
{#if initial.overrideDiscovery}
	<p class="mt-1 text-sm text-muted-foreground" data-testid="template-pinned-hint">{m['admin.templates.pinnedHint']()}</p>
{/if}
<form class="mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-4" onsubmit={save}>
	<FormField label={m['admin.templates.fieldName']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} maxLength={63} bind:value={name} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.profiles.sockets']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} type="number" min={1} bind:value={sockets} required />
		{/snippet}
	</FormField>
	<FormField label={m['vms.hardware.cores']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} type="number" min={1} max={32} bind:value={cores} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.profiles.memoryMb']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} type="number" min={128} max={65536} bind:value={memoryMB} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.description']()} hint={m['admin.templates.fieldDescriptionHint']()} class="sm:col-span-2 lg:col-span-4">
		{#snippet children({ id, describedBy, invalid })}
			<Textarea {id} {describedBy} {invalid} rows={3} maxLength={TEMPLATE_DESCRIPTION_MAX} showCount bind:value={description} />
		{/snippet}
	</FormField>
	<div class="flex justify-end gap-2 sm:col-span-2 lg:col-span-4">
		<Button variant="secondary" onclick={onClose}>{m['policy.cancel']()}</Button>
		<Button type="submit" disabled={saving} data-testid="template-save">{saving ? m['policy.saving']() : m['common.save']()}</Button>
	</div>
</form>
