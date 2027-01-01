<script lang="ts">
	/**
	 * Every hour and every fifth minute, one click each. Arrow keys move and
	 * choose within a group, like native radio buttons.
	 */
	import { tick } from 'svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		hour: number;
		minute: number;
		/** False until a time is chosen: nothing is marked then. */
		chosen: boolean;
		onSelect: (hour: number, minute: number) => void;
	}

	let { hour, minute, chosen, onSelect }: Props = $props();

	const COLUMNS = 6;
	const MINUTE_STEP = 5;
	const HOURS = Array.from({ length: 24 }, (_, i) => i);
	const MINUTES = Array.from({ length: 60 / MINUTE_STEP }, (_, i) => i * MINUTE_STEP);
	const STEPS: Record<string, number> = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: COLUMNS, ArrowUp: -COLUMNS };

	const pad = (value: number): string => String(value).padStart(2, '0');

	/** A typed minute may sit between two choices: the one before it takes the focus. */
	const focusable = (values: number[], value: number): number => values.findLast((option) => option <= value) ?? 0;

	async function handleKeydown(event: KeyboardEvent, values: number[], current: number, select: (value: number) => void): Promise<void> {
		const step = STEPS[event.key];
		if (step === undefined) return;
		event.preventDefault();
		const group = event.currentTarget as HTMLElement;
		const next = values[(values.indexOf(current) + step + values.length) % values.length];
		if (next === undefined) return;
		select(next);
		await tick();
		group.querySelector<HTMLElement>('button[tabindex="0"]')?.focus();
	}
</script>

{#snippet choices(title: string, values: number[], value: number, name: (value: string) => string, select: (value: number) => void)}
	<p class="flex h-8 items-center text-xs font-medium text-muted-foreground" aria-hidden="true">{title}</p>
	<div role="radiogroup" tabindex="-1" aria-label={title} class="grid grid-cols-6" onkeydown={(event) => void handleKeydown(event, values, focusable(values, value), select)}>
		{#each values as option (option)}
			<button
				type="button"
				role="radio"
				aria-checked={chosen && option === value}
				tabindex={option === focusable(values, value) ? 0 : -1}
				aria-label={name(pad(option))}
				class="flex h-9 w-9 items-center justify-center rounded-control text-sm tabular-nums pv-focus {chosen && option === value
					? 'bg-ink font-semibold text-ink-foreground'
					: 'text-foreground hover:bg-muted'}"
				onclick={() => select(option)}
			>
				{pad(option)}
			</button>
		{/each}
	</div>
{/snippet}

<div class="w-54">
	{@render choices(m['datePicker.hours'](), HOURS, hour, (value) => m['datePicker.hour']({ value }), (value) => onSelect(value, minute))}
	{@render choices(m['datePicker.minutes'](), MINUTES, minute, (value) => m['datePicker.minute']({ value }), (value) => onSelect(hour, value))}
</div>
