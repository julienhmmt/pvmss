<script lang="ts">
	import { untrack } from 'svelte';
	import {
		generateSecret,
		getWebhookContext,
		WEBHOOK_FORMATS,
		type Webhook,
		type WebhookFormat
	} from './webhook.svelte';
	import { eventLabel, formatLabels } from './labels';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import CopyButton from '#lib/shared/ui/CopyButton.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	/** Edits `webhook`, or creates one when it is null. The parent remounts it to switch. */
	let { webhook, onClose }: { webhook: Webhook | null; onClose: () => void } = $props();

	const store = getWebhookContext();

	// The form keeps its own copy of what was stored when it opened.
	const initial = untrack(() => webhook);
	let name = $state(initial?.name ?? '');
	let enabled = $state(initial?.enabled ?? true);
	let format: string = $state(initial?.format ?? 'discord');
	let allowPrivate = $state(initial?.allowPrivate ?? false);
	let events: readonly string[] = $state(initial?.events ?? []);
	let url = $state('');
	let secret = $state('');

	const formatOptions = $derived(WEBHOOK_FORMATS.map((value) => ({ value, label: formatLabels[value]() })));

	function toggleEvent(event: string, selected: boolean): void {
		events = selected ? [...events, event] : events.filter((item) => item !== event);
	}

	async function onSave(): Promise<void> {
		const saved = await store.save(initial?.id ?? null, {
			name: name.trim(),
			enabled,
			format: format as WebhookFormat,
			url: url.trim(),
			secret,
			allowPrivate,
			events: [...events]
		});
		if (saved) onClose();
	}
</script>

<Card pad="lg" title={initial ? m['admin.webhook.editTitle']({ name: initial.name }) : m['admin.webhook.add']()}>
	<form class="grid max-w-2xl gap-5" onsubmit={(event) => { event.preventDefault(); void onSave(); }}>
		<FormField label={m['admin.webhook.name']()} hint={m['admin.webhook.nameHint']()}>
			{#snippet children({ id, describedBy })}
				<TextField {id} {describedBy} type="text" required maxlength={64} bind:value={name} />
			{/snippet}
		</FormField>

		<Checkbox label={m['admin.webhook.enabled']()} hint={m['admin.webhook.enabledHint']()} bind:checked={enabled} />

		<FormField label={m['admin.webhook.format.label']()} hint={m['admin.webhook.format.hint']()}>
			{#snippet children({ id, describedBy })}
				<Select {id} {describedBy} options={formatOptions} bind:value={format} />
			{/snippet}
		</FormField>

		<FormField
			label={m['admin.webhook.url']()}
			hint={initial?.host ? m['admin.webhook.urlStored']({ host: initial.host }) : m['admin.webhook.urlHint']()}
		>
			{#snippet children({ id, describedBy })}
				<TextField {id} {describedBy} type="url" autocomplete="off" placeholder="https://" bind:value={url} />
			{/snippet}
		</FormField>

		<FormField
			label={m['admin.webhook.secret']()}
			optional={format !== 'json'}
			hint={initial?.hasSecret ? m['admin.webhook.secretStored']() : m['admin.webhook.secretHint']()}
		>
			{#snippet children({ id, describedBy })}
				<div class="flex flex-wrap items-center gap-2">
					<TextField
						{id}
						{describedBy}
						class="min-w-0 flex-1"
						type="password"
						autocomplete="new-password"
						reveal
						bind:value={secret}
					/>
					<Button variant="secondary" onclick={() => { secret = generateSecret(); }}>
						{m['admin.webhook.generate']()}
					</Button>
					{#if secret !== ''}<CopyButton value={secret} variant="secondary" />{/if}
				</div>
			{/snippet}
		</FormField>

		<fieldset class="grid gap-2">
			<legend class="mb-2 text-sm font-medium text-foreground">{m['admin.webhook.events']()}</legend>
			{#each store.settings?.availableEvents ?? [] as event (event)}
				<Checkbox
					label={eventLabel(event)}
					checked={events.includes(event)}
					onToggle={(selected) => toggleEvent(event, selected)}
				/>
			{/each}
		</fieldset>

		<Checkbox
			variant="warning"
			label={m['admin.webhook.allowPrivate']()}
			hint={m['admin.webhook.allowPrivateHint']()}
			bind:checked={allowPrivate}
		/>

		{#if store.saveError}<Alert>{store.saveError}</Alert>{/if}

		<div class="flex flex-wrap items-center gap-2">
			<Button type="submit" loading={store.saving}>{m['common.save']()}</Button>
			<Button variant="secondary" disabled={store.saving} onclick={onClose}>{m['common.cancel']()}</Button>
		</div>
	</form>
</Card>
