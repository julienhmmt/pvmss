<script lang="ts">
	import type { DarkPalette } from './theme.svelte';

	let { palette, compact = false }: { palette: DarkPalette; compact?: boolean } = $props();
</script>

<span
	aria-hidden="true"
	data-palette={palette}
	class="dark flex shrink-0 rounded-md border border-border bg-background {compact ? 'h-7 w-11 gap-0.5 p-0.5' : 'h-14 w-22 gap-1 p-1'}"
>
	<span class="w-1/5 rounded-sm bg-muted"></span>
	<span class="flex flex-1 flex-col justify-center rounded-sm bg-card {compact ? 'gap-1 px-1' : 'gap-1.5 px-2'}">
		<span class="w-3/4 rounded bg-primary {compact ? 'h-0.5' : 'h-1.5'}"></span>
		<span class="h-0.5 rounded bg-muted-foreground"></span>
		{#if !compact}
			<span class="h-0.5 w-2/3 rounded bg-muted-foreground-subtle"></span>
		{/if}
	</span>
</span>
