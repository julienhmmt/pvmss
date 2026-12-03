<script lang="ts">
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
	let values = $state<AdminTemplatePatch>({
		node: template.node,
		name: template.name,
		diskStorage: template.diskStorage,
		diskSizeGB: template.diskSizeGB,
		diskBus: template.diskBus,
		description: template.description
	});
</script>

<h3 class="text-sm font-semibold">{m['admin.templates.editTitle']({ vmid: template.vmid })}</h3>
<p class="mt-1 text-sm text-muted-foreground">{m['admin.templates.overrideHint']()}</p>
<form class="mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-5" onsubmit={(event) => { event.preventDefault(); onSave({ ...values }); }}>
	<FormField label={m['admin.templates.fieldNode']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} bind:value={values.node} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.fieldName']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} bind:value={values.name} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.fieldDiskStorage']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} bind:value={values.diskStorage} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.fieldDiskSizeGB']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} type="number" min={0} bind:value={values.diskSizeGB} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.fieldDiskBus']()} required>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} bind:value={values.diskBus} required />
		{/snippet}
	</FormField>
	<FormField label={m['admin.templates.description']()} hint={m['admin.templates.fieldDescriptionHint']()} class="sm:col-span-2 lg:col-span-5">
		{#snippet children({ id, describedBy, invalid })}
			<Textarea {id} {describedBy} {invalid} rows={3} maxLength={TEMPLATE_DESCRIPTION_MAX} showCount bind:value={values.description} />
		{/snippet}
	</FormField>
	<div class="flex justify-end gap-2 sm:col-span-2 lg:col-span-5">
		<Button variant="secondary" onclick={onClose}>{m['policy.cancel']()}</Button>
		<Button type="submit" disabled={saving}>{saving ? m['policy.saving']() : m['common.save']()}</Button>
	</div>
</form>
