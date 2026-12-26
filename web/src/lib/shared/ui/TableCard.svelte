<script lang="ts">
	/**
	 * Shared shell for admin data tables, with an optional toolbar and a
	 * horizontally scrollable body.
	 */
	import type { Snippet } from 'svelte';

	interface Props {
		/** Rendered in a bordered header bar above the table. Omit to hide. */
		toolbar?: Snippet;
		/** The table content (a `<table>` element). */
		children: Snippet;
		/** Rendered below the table (pagination). */
		footer?: Snippet;
		/** Extra classes on the outer card. */
		class?: string;
	}

	let { toolbar, footer, children, class: extra = '' }: Props = $props();
</script>

<section class="overflow-hidden rounded-xl border border-border bg-card shadow-card {extra}">
	{#if toolbar}
		<div class="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
			{@render toolbar()}
		</div>
	{/if}
	<div class="@container overflow-x-auto">
		{@render children()}
	</div>
	{@render footer?.()}
</section>
