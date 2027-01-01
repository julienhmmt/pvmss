<script lang="ts">
	import { onMount } from 'svelte';
	import { setWebhookContext } from './webhook.svelte';
	import WebhookPanel from './WebhookPanel.svelte';

	const store = setWebhookContext();
	onMount(() => void store.load());
</script>

<WebhookPanel />
