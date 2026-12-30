<script lang="ts">
	import { deliveryErrorMessage, getWebhookContext, type Webhook, type WebhookDelivery } from './webhook.svelte';
	import { eventLabel } from './labels';
	import WebhookForm from './WebhookForm.svelte';
	import WebhookSummary from './WebhookSummary.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = getWebhookContext();
	const stored = $derived(store.settings);

	// The webhook in the form: null is a new one, undefined means no form.
	let editing = $state.raw<Webhook | null | undefined>(undefined);
	let doomed = $state.raw<Webhook | null>(null);
	let confirmOpen = $state(false);

	const active = $derived(stored?.webhooks.filter((webhook) => webhook.enabled).length ?? 0);
	const status = $derived(
		stored?.webhooks.length === 0
			? { tone: 'warn' as const, label: m['admin.notifications.notConfigured']() }
			: active === 0
				? { tone: 'info' as const, label: m['admin.webhook.current.off']() }
				: { tone: 'ok' as const, label: m['admin.webhook.activeCount']({ count: active }) }
	);

	const full = $derived(stored !== null && stored.webhooks.length >= stored.max);

	const statuses: Record<WebhookDelivery['status'], { tone: 'ok' | 'info' | 'error'; label: () => string }> = {
		pending: { tone: 'info', label: m['admin.webhook.status.pending'] },
		sending: { tone: 'info', label: m['admin.webhook.status.sending'] },
		sent: { tone: 'ok', label: m['admin.webhook.status.sent'] },
		failed: { tone: 'error', label: m['admin.webhook.status.failed'] }
	};

	function edit(webhook: Webhook | null): void {
		store.clearNotices();
		editing = webhook;
	}

	function askDelete(webhook: Webhook): void {
		store.clearNotices();
		doomed = webhook;
		confirmOpen = true;
	}

	async function onDelete(): Promise<void> {
		if (!doomed || !(await store.remove(doomed.id))) return;
		if (editing?.id === doomed.id) editing = undefined;
		confirmOpen = false;
	}
</script>

<Card pad="lg" title={m['admin.webhook.title']()} description={m['admin.webhook.description']()}>
	{#snippet actions()}
		{#if stored}<Pill tone={status.tone} label={status.label} />{/if}
	{/snippet}
	{#if store.loading}
		<p class="text-sm text-muted-foreground" role="status" aria-live="polite">{m['common.loading']()}</p>
	{:else if store.error}
		<Alert>{store.error}</Alert>
	{:else if stored}
		<div class="grid gap-4">
			<div class="flex flex-wrap items-center justify-between gap-3">
				<p class="text-sm text-muted-foreground">
					{m['admin.webhook.count']({ count: stored.webhooks.length, max: stored.max })}
				</p>
				<Button disabled={full} onclick={() => edit(null)}>{m['admin.webhook.add']()}</Button>
			</div>
			{#if stored.webhooks.length === 0}
				<p class="text-sm text-muted-foreground">{m['admin.webhook.current.none']()}</p>
			{:else}
				<ul class="grid gap-4">
					{#each stored.webhooks as webhook (webhook.id)}
						<li class="grid gap-3 rounded-lg border border-border p-4">
							<div class="flex flex-wrap items-center gap-3">
								<h3 class="min-w-0 break-words text-sm font-semibold text-foreground">{webhook.name}</h3>
								<Pill
									tone={webhook.enabled ? 'ok' : 'info'}
									label={webhook.enabled ? m['admin.webhook.current.on']() : m['admin.webhook.current.off']()}
								/>
							</div>
							<WebhookSummary {webhook} />
							<div class="flex flex-wrap items-center gap-2">
								<Button
									variant="secondary"
									size="sm"
									loading={store.testing === webhook.id}
									disabled={webhook.host === '' || store.testing !== null}
									onclick={() => void store.test(webhook.id)}
								>
									{m['admin.webhook.test']()}
								</Button>
								<Button variant="secondary" size="sm" onclick={() => edit(webhook)}>{m['common.edit']()}</Button>
								<Button variant="destructive" size="sm" onclick={() => askDelete(webhook)}>{m['common.delete']()}</Button>
							</div>
							<div aria-live="polite">
								{#if store.testResult?.id === webhook.id}
									{#if store.testResult.delivered}
										<p class="text-sm text-muted-foreground">{m['admin.webhook.testSent']()}</p>
									{:else}
										<Alert>{deliveryErrorMessage(store.testResult.error)}</Alert>
									{/if}
								{/if}
							</div>
						</li>
					{/each}
				</ul>
			{/if}
			<div aria-live="polite">
				{#if store.testError}<Alert>{store.testError}</Alert>{/if}
				{#if store.saved}<p class="text-sm text-muted-foreground">{m['admin.webhook.saved']()}</p>{/if}
			</div>
		</div>
	{/if}
</Card>

{#if editing !== undefined}
	{#key editing?.id ?? 0}
		<WebhookForm webhook={editing} onClose={() => { editing = undefined; }} />
	{/key}
{/if}

<ConfirmDialog
	bind:open={confirmOpen}
	title={m['admin.webhook.deleteTitle']()}
	message={m['admin.webhook.deleteMessage']({ name: doomed?.name ?? '' })}
	confirmLabel={m['common.delete']()}
	cancelLabel={m['common.cancel']()}
	confirming={store.deleting}
	error={store.deleteError}
	onConfirm={() => void onDelete()}
	onClose={() => { confirmOpen = false; }}
/>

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
							{delivery.webhook} - {eventLabel(delivery.event)}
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
