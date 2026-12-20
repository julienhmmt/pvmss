<script lang="ts">
	import Alert from '#lib/shared/ui/Alert.svelte';
	import { m } from '#lib/paraglide/messages.js';

	let { keys }: { keys: string[] } = $props();
</script>

<Alert tone="warning">{m['totp.recovery.once']()}</Alert>
<!-- select-all: one click selects every key to copy them. -->
<ul class="mt-3 grid select-all gap-1 rounded-md bg-muted p-3 text-center font-mono text-sm sm:grid-cols-2" data-testid="recovery-keys">
	{#each keys as key (key)}
		<li>{key}</li>
	{/each}
</ul>
