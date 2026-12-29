<script lang="ts">
	import {
		deliveryErrorMessage,
		generateSecret,
		getWebhookContext,
		WEBHOOK_FORMATS,
		type WebhookDelivery,
		type WebhookFormat,
		type WebhookSettings
	} from './webhook.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import CopyButton from '#lib/shared/ui/CopyButton.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = getWebhookContext();

	// The form follows the stored settings and keeps local edits until the
	// next load or save.
	const stored = $derived(store.settings);
	let enabled = $derived(stored?.enabled ?? false);
	let format: string = $derived(stored?.format ?? 'json');
	let allowPrivate = $derived(stored?.allowPrivate ?? false);
	let events: readonly string[] = $derived(stored?.events ?? []);
	let url = $state('');
	let secret = $state('');

	const formatLabels: Record<WebhookFormat, () => string> = {
		json: m['admin.webhook.format.json'],
		slack: () => 'Slack',
		teams: () => 'Microsoft Teams',
		discord: () => 'Discord'
	};
	const eventLabels: Record<string, () => string> = {
		'quota_request.created': m['admin.webhook.event.quotaRequested'],
		'quota_request.decided': m['admin.webhook.event.quotaDecided'],
		'snapshot.failed': m['admin.webhook.event.snapshotFailed'],
		'cluster.unreachable': m['admin.webhook.event.clusterUnreachable'],
		'lease.expiring': m['admin.webhook.event.leaseExpiring'],
		'lease.expired': m['admin.webhook.event.leaseExpired']
	};
	const statuses: Record<WebhookDelivery['status'], { tone: 'ok' | 'info' | 'error'; label: () => string }> = {
		pending: { tone: 'info', label: m['admin.webhook.status.pending'] },
		sending: { tone: 'info', label: m['admin.webhook.status.sending'] },
		sent: { tone: 'ok', label: m['admin.webhook.status.sent'] },
		failed: { tone: 'error', label: m['admin.webhook.status.failed'] }
	};

	const formatOptions = $derived(WEBHOOK_FORMATS.map((value) => ({ value, label: formatLabels[value]() })));

	function isDirty(settings: WebhookSettings): boolean {
		return (
			url !== '' ||
			secret !== '' ||
			enabled !== settings.enabled ||
			format !== settings.format ||
			allowPrivate !== settings.allowPrivate ||
			events.length !== settings.events.length ||
			events.some((event) => !settings.events.includes(event))
		);
	}

	function toggleEvent(event: string, selected: boolean): void {
		events = selected ? [...events, event] : events.filter((item) => item !== event);
	}

	async function onSave(): Promise<void> {
		const saved = await store.save({
			enabled,
			format: format as WebhookFormat,
			url: url.trim(),
			secret,
			allowPrivate,
			events: [...events]
		});
		if (saved) {
			url = '';
			secret = '';
		}
	}
</script>

<Card pad="lg" title={m['admin.webhook.title']()} description={m['admin.webhook.description']()}>
	{#if store.loading}
		<p class="text-sm text-muted-foreground" role="status" aria-live="polite">{m['common.loading']()}</p>
	{:else if store.error}
		<Alert>{store.error}</Alert>
	{:else if stored}
		<form class="grid max-w-2xl gap-5" onsubmit={(event) => { event.preventDefault(); void onSave(); }}>
			<Checkbox label={m['admin.webhook.enabled']()} hint={m['admin.webhook.enabledHint']()} bind:checked={enabled} />

			<FormField label={m['admin.webhook.format.label']()} hint={m['admin.webhook.format.hint']()}>
				{#snippet children({ id, describedBy })}
					<Select {id} {describedBy} options={formatOptions} bind:value={format} />
				{/snippet}
			</FormField>

			<FormField
				label={m['admin.webhook.url']()}
				hint={stored.host ? m['admin.webhook.urlStored']({ host: stored.host }) : m['admin.webhook.urlHint']()}
			>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} type="url" autocomplete="off" placeholder="https://" bind:value={url} />
				{/snippet}
			</FormField>

			<FormField
				label={m['admin.webhook.secret']()}
				optional={format !== 'json'}
				hint={stored.hasSecret ? m['admin.webhook.secretStored']() : m['admin.webhook.secretHint']()}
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
				{#each stored.availableEvents as event (event)}
					<Checkbox
						label={eventLabels[event]?.() ?? event}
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

			<div class="flex flex-wrap items-center gap-2">
				<Button type="submit" loading={store.saving} disabled={!isDirty(stored)}>{m['common.save']()}</Button>
				<Button
					variant="secondary"
					loading={store.testing}
					disabled={stored.host === '' || isDirty(stored) || store.saving}
					onclick={() => void store.test()}
				>
					{m['admin.webhook.test']()}
				</Button>
				<span class="text-xs text-muted-foreground">{m['admin.webhook.testHint']()}</span>
			</div>
		</form>

		<div class="mt-4 grid gap-2" aria-live="polite">
			{#if store.saveError}<Alert>{store.saveError}</Alert>{/if}
			{#if store.testError}<Alert>{store.testError}</Alert>{/if}
			{#if store.saved}<p class="text-sm text-muted-foreground">{m['admin.webhook.saved']()}</p>{/if}
			{#if store.testResult?.delivered}
				<p class="text-sm text-muted-foreground">{m['admin.webhook.testSent']()}</p>
			{:else if store.testResult}
				<Alert>{deliveryErrorMessage(store.testResult.error)}</Alert>
			{/if}
		</div>
	{/if}
</Card>

{#if stored}
	<Card pad="lg" title={m['admin.webhook.recent']()}>
		{#if stored.deliveries.length === 0}
			<p class="text-sm text-muted-foreground">{m['admin.webhook.recentEmpty']()}</p>
		{:else}
			<ul class="divide-y divide-border">
				{#each stored.deliveries as delivery, index (index)}
					<li class="flex flex-wrap items-center gap-x-4 gap-y-1 py-2 text-sm">
						<time class="font-mono text-xs tabular-nums text-muted-foreground" datetime={delivery.createdAt}>
							{formatDateTime(delivery.createdAt, 'short')}
						</time>
						<span class="min-w-0 flex-1">
							{eventLabels[delivery.event]?.() ?? delivery.event}
							{#if delivery.error}
								<span class="block text-xs text-muted-foreground">{deliveryErrorMessage(delivery.error)}</span>
							{/if}
						</span>
						<Pill tone={statuses[delivery.status].tone} label={statuses[delivery.status].label()} />
					</li>
				{/each}
			</ul>
		{/if}
	</Card>
{/if}
