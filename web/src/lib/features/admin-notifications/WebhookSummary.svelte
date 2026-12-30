<script lang="ts">
	import { eventLabel, formatLabels } from './labels';
	import type { WebhookSettings } from './webhook.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { m } from '#lib/paraglide/messages.js';

	/** What the server has stored, not what the form currently holds. */
	let { settings }: { settings: WebhookSettings } = $props();
</script>

<Card pad="lg" title={m['admin.webhook.current.title']()}>
	<div data-testid="webhook-summary">
		{#if settings.host === ''}
			<p class="text-sm text-muted-foreground">{m['admin.webhook.current.none']()}</p>
		{:else}
			<dl class="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]">
				<dt class="text-muted-foreground">{m['admin.webhook.current.status']()}</dt>
				<dd>
					<Pill
						tone={settings.enabled ? 'ok' : 'info'}
						label={settings.enabled ? m['admin.webhook.current.on']() : m['admin.webhook.current.off']()}
					/>
				</dd>
				<dt class="text-muted-foreground">{m['admin.webhook.format.label']()}</dt>
				<dd>{formatLabels[settings.format]()}</dd>
				<dt class="text-muted-foreground">{m['admin.webhook.current.destination']()}</dt>
				<dd class="break-all font-mono">{settings.host}</dd>
				<dt class="text-muted-foreground">{m['admin.webhook.secret']()}</dt>
				<dd>{settings.hasSecret ? m['admin.webhook.current.secretSet']() : m['admin.webhook.current.secretNone']()}</dd>
				<dt class="text-muted-foreground">{m['admin.webhook.current.private']()}</dt>
				<dd>{settings.allowPrivate ? m['admin.webhook.current.privateAllowed']() : m['admin.webhook.current.privateRefused']()}</dd>
				<dt class="text-muted-foreground">{m['admin.webhook.events']()}</dt>
				<dd>
					{#if settings.events.length === 0}
						{m['admin.webhook.current.noEvents']()}
					{:else}
						<ul>
							{#each settings.events as event (event)}
								<li>{eventLabel(event)}</li>
							{/each}
						</ul>
					{/if}
				</dd>
			</dl>
		{/if}
	</div>
</Card>
