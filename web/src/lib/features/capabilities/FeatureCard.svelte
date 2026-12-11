<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		title: () => string;
		description: () => string;
		icon: Snippet;
		headingLevel?: 'h2' | 'h3';
	}

	let { title, description, icon, headingLevel = 'h3' }: Props = $props();
</script>

<div class="rounded-xl border border-border bg-card p-6 text-card-foreground">
	<div class="mb-3 inline-flex rounded-xl bg-muted p-2.5 text-muted-foreground">
		{@render icon()}
	</div>
	<svelte:element this={headingLevel} class="text-base font-semibold tracking-tight">
		{title()}
	</svelte:element>
	<p class="mt-1.5 text-sm text-muted-foreground">{description()}</p>
</div>
