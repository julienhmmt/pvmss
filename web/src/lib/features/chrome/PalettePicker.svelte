<script lang="ts">
	import { getThemeContext, PALETTE_NAMES, PALETTES } from './theme.svelte';
	import PalettePreview from './PalettePreview.svelte';

	let { compact = false }: { compact?: boolean } = $props();
	const theme = getThemeContext();
</script>

<div class={compact ? 'grid gap-0.5' : 'mt-3 grid grid-cols-1 gap-2 @[38rem]:grid-cols-5'}>
	{#each PALETTES as palette (palette)}
		<label class="relative flex cursor-pointer items-center rounded-lg text-sm transition-colors hover:bg-muted has-focus-visible:ring-2 has-focus-visible:ring-ring has-focus-visible:ring-offset-1 has-focus-visible:ring-offset-card {compact
			? 'gap-2.5 px-2 py-2 has-checked:bg-primary/10 dark:has-checked:bg-muted'
			: 'gap-2 border border-border p-2.5 has-checked:border-primary has-checked:bg-primary/5 has-checked:shadow-[inset_0_0_0_1px_var(--primary)] dark:has-checked:shadow-none @[38rem]:flex-col'}">
			<input
				type="radio"
				name={compact ? 'sidebar-palette' : 'palette'}
				value={palette}
				checked={theme.palette === palette}
				onchange={() => theme.setPalette(palette)}
				class="absolute inset-0 size-full cursor-pointer opacity-0"
			/>
			<PalettePreview {palette} {compact} />
			<span class="flex min-w-0 flex-1 items-center justify-between gap-1 {compact ? '' : '@[38rem]:w-full'}">
				<span class={theme.palette === palette ? 'font-semibold text-foreground' : 'font-medium text-muted-foreground'}>{PALETTE_NAMES[palette]}</span>
				{#if theme.palette === palette}
					<svg class="size-4 shrink-0 text-primary" aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
						<path d="m3 8 3 3 7-7" />
					</svg>
				{/if}
			</span>
		</label>
	{/each}
</div>
