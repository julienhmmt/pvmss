<script lang="ts">
	import type { Snippet } from 'svelte';

	/**
	 * Teaching empty-state for zero-row result sets. The tinted icon disc is
	 * deliberate so an empty table does not read as a loading failure;
	 * `tone="error"` covers unreachable-cluster style states.
	 */
	type Tone = 'neutral' | 'error';

	interface Props {
		title: string;
		description?: string;
		icon?: Snippet;
		actions?: Snippet;
		tone?: Tone;
		class?: string;
		dataTestid?: string;
	}

	let {
		title,
		description,
		icon,
		actions,
		tone = 'neutral',
		class: className = '',
		dataTestid
	}: Props = $props();

	const discTone: Record<Tone, string> = {
		neutral: 'border-border bg-muted text-muted-foreground',
		error: 'border-destructive-soft-border bg-destructive-soft text-destructive-soft-foreground'
	};
</script>

<div
	class="flex flex-col items-center justify-center gap-4 px-6 py-14 text-center {className}"
	data-testid={dataTestid}
>
	{#if icon}
		<div
			class="flex h-12 w-12 items-center justify-center rounded-full border {discTone[tone]}"
			aria-hidden="true"
		>
			{@render icon()}
		</div>
	{/if}
	<div class="max-w-md">
		<p class="text-base font-semibold text-foreground">{title}</p>
		{#if description}
			<p class="mt-1.5 text-sm text-muted-foreground">{description}</p>
		{/if}
	</div>
	{#if actions}
		<div class="flex flex-wrap items-center justify-center gap-2">{@render actions()}</div>
	{/if}
</div>
