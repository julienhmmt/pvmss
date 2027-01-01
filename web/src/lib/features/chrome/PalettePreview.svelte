<script lang="ts">
	import { getThemeContext, type Palette } from './theme.svelte';

	const theme = getThemeContext();
	let { palette, compact = false }: { palette: Palette; compact?: boolean } = $props();
</script>

<span
	aria-hidden="true"
	data-palette={palette}
	class="{theme.current === 'dark' ? 'dark' : 'palette-preview'} flex shrink-0 overflow-hidden rounded-md border border-border bg-background {compact ? 'h-7 w-11' : 'h-14 w-22 @[38rem]:w-full'}"
>
	<span class="flex w-[28%] flex-col border-r border-sidebar-border bg-sidebar dark:border-transparent {compact ? 'gap-1 p-0.5' : 'gap-1.5 p-1'}">
		<span class="rounded-sm bg-primary-solid {compact ? 'h-1' : 'h-2'}"></span>
		<span class="h-0.5 rounded bg-muted-foreground"></span>
		<span class="h-0.5 w-2/3 rounded bg-muted-foreground-subtle"></span>
	</span>
	<span class="flex flex-1 flex-col {compact ? 'gap-0.5 p-0.5' : 'gap-1 p-1.5'}">
		<span class="flex items-center justify-between">
			<span class="h-0.5 w-1/3 rounded bg-foreground"></span>
			<span class="w-1/3 rounded-sm bg-primary-solid {compact ? 'h-1' : 'h-2'}"></span>
		</span>
		<span class="flex flex-1 flex-col justify-evenly rounded-sm bg-card ring-1 ring-inset ring-border dark:ring-0 {compact ? 'px-1' : 'px-1.5'}">
			<span class="h-0.5 w-3/4 rounded bg-primary"></span>
			<span class="h-0.5 rounded bg-muted-foreground"></span>
			{#if !compact}<span class="h-0.5 w-2/3 rounded bg-muted-foreground-subtle"></span>{/if}
		</span>
	</span>
</span>
