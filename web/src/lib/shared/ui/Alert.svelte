<script lang="ts">
	/**
	 * Inline banner for store/action-level failures or cautions. Use
	 * `role="status"` when the message is not itself the error. `pad` is a
	 * prop because directional utilities would defeat a `p-*` override.
	 */
	import type { Snippet } from 'svelte';
	import ErrorIcon from './icons/ErrorIcon.svelte';
	import WarningIcon from './icons/WarningIcon.svelte';
	import InfoIcon from './icons/InfoIcon.svelte';

	type Tone = 'error' | 'warning' | 'info';

	interface Props {
		tone?: Tone;
		role?: 'alert' | 'status';
		/** Overrides the tone's default icon. Pass nothing to hide it entirely. */
		icon?: Snippet | false;
		/** Density: `sm` is the compact inline banner, `lg` the roomy standalone panel. */
		pad?: 'sm' | 'lg';
		class?: string;
		children: Snippet;
		[key: string]: unknown;
	}

	let { tone = 'error', role = 'alert', icon, pad = 'sm', class: klass = '', children, ...rest }: Props = $props();

	const tones: Record<Tone, { wrap: string; icon: string }> = {
		error: {
			wrap: 'border-destructive-soft-border bg-destructive-soft text-destructive-soft-foreground',
			icon: 'text-destructive'
		},
		warning: {
			wrap: 'border-warning-soft-border bg-warning-soft text-warning-soft-foreground',
			icon: 'text-warning'
		},
		info: {
			wrap: 'border-info-soft-border bg-info-soft text-info-soft-foreground',
			icon: 'text-info'
		}
	};

	const defaultIcons: Record<Tone, typeof ErrorIcon> = {
		error: ErrorIcon,
		warning: WarningIcon,
		info: InfoIcon
	};
</script>

<div
	{role}
	aria-live={role === 'alert' ? 'assertive' : 'polite'}
	class="flex items-start gap-2.5 rounded-xl border {pad === 'lg'
		? 'p-5'
		: 'px-3 py-2.5'} text-sm font-medium {tones[tone].wrap} {klass}"
	{...rest}
>
	{#if icon !== false}
		<span class="mt-0.5 shrink-0 {tones[tone].icon}">
			{#if icon}
				{@render icon()}
			{:else}
				{const DefaultIcon = $derived(defaultIcons[tone])}
				<DefaultIcon class="h-4 w-4" />
			{/if}
		</span>
	{/if}
	<div class="min-w-0">
		{@render children()}
	</div>
</div>
