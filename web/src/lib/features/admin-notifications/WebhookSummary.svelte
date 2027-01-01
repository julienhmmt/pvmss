<script lang="ts">
	import { eventLabel, formatLabels } from './labels';
	import type { Webhook } from './webhook.svelte';
	import { m } from '#lib/paraglide/messages.js';

	/** What the server has stored for one webhook. */
	let { webhook }: { webhook: Webhook } = $props();
</script>

<dl class="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]">
	<dt class="text-muted-foreground">{m['admin.webhook.format.label']()}</dt>
	<dd>{formatLabels[webhook.format]()}</dd>
	<dt class="text-muted-foreground">{m['admin.webhook.current.destination']()}</dt>
	<dd class="break-all font-mono">{webhook.host || m['admin.webhook.current.noUrl']()}</dd>
	<dt class="text-muted-foreground">{m['admin.webhook.secret']()}</dt>
	<dd>{webhook.hasSecret ? m['admin.webhook.current.secretSet']() : m['admin.webhook.current.secretNone']()}</dd>
	<dt class="text-muted-foreground">{m['admin.webhook.current.private']()}</dt>
	<dd>{webhook.allowPrivate ? m['admin.webhook.current.privateAllowed']() : m['admin.webhook.current.privateRefused']()}</dd>
	<dt class="text-muted-foreground">{m['admin.webhook.events']()}</dt>
	<dd>
		{#if webhook.events.length === 0}
			{m['admin.webhook.current.noEvents']()}
		{:else}
			{webhook.events.map(eventLabel).join(', ')}
		{/if}
	</dd>
</dl>
