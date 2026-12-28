<script lang="ts">
	/**
	 * A clickable 24-hour clock face: the hour first (0-11 outside, 12-23
	 * inside), then the minutes by five. Arrow keys go around the dial.
	 */
	import { tick } from 'svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		hour: number;
		minute: number;
		/** False until a time is chosen: the face then marks nothing. */
		chosen: boolean;
		onSelect: (hour: number, minute: number) => void;
	}

	let { hour, minute, chosen, onSelect }: Props = $props();

	type Part = 'hour' | 'minute';
	const POSITIONS = 12;
	const MINUTE_STEP = 5;
	// Percent of the face's width.
	const OUTER_RADIUS = 41;
	const INNER_RADIUS = 26;
	const range = (length: number, step = 1): number[] => Array.from({ length }, (_, i) => i * step);
	const values: Record<Part, number[]> = { hour: range(2 * POSITIONS), minute: range(POSITIONS, MINUTE_STEP) };

	let part = $state<Part>('hour');
	let faceEl: HTMLElement | null = $state(null);

	const current = $derived(part === 'hour' ? hour : minute);
	const handAngle = $derived(part === 'hour' ? (hour % POSITIONS) * 30 : minute * 6);
	const handLength = $derived(part === 'hour' && hour >= POSITIONS ? INNER_RADIUS : OUTER_RADIUS);
	// A typed minute may sit between two marks: the nearest one takes the focus.
	const focusable = $derived(part === 'hour' ? hour : Math.floor(minute / MINUTE_STEP) * MINUTE_STEP);

	const pad = (value: number): string => String(value).padStart(2, '0');
	const label = (kind: Part, value: number): string =>
		kind === 'hour' ? m['datePicker.hour']({ value: pad(value) }) : m['datePicker.minute']({ value: pad(value) });

	function position(value: number, index: number): string {
		const radius = part === 'hour' && value >= POSITIONS ? INNER_RADIUS : OUTER_RADIUS;
		const angle = ((index % POSITIONS) * Math.PI) / 6;
		return `left: ${50 + radius * Math.sin(angle)}%; top: ${50 - radius * Math.cos(angle)}%;`;
	}

	async function focusValue(): Promise<void> {
		await tick();
		faceEl?.querySelector<HTMLElement>('button[tabindex="0"]')?.focus();
	}

	function set(value: number): void {
		if (part === 'hour') onSelect(value, minute);
		else onSelect(hour, value);
	}

	function pick(value: number): void {
		set(value);
		if (part === 'minute') return;
		part = 'minute';
		void focusValue();
	}

	function handleKeydown(event: KeyboardEvent): void {
		const steps: Record<string, number> = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1 };
		const step = steps[event.key];
		if (step === undefined) return;
		event.preventDefault();
		const options = values[part];
		const next = options[(options.indexOf(focusable) + step + options.length) % options.length];
		if (next === undefined) return;
		set(next);
		void focusValue();
	}
</script>

{#snippet partButton(kind: Part, value: number)}
	<button
		type="button"
		aria-pressed={part === kind}
		aria-label={label(kind, value)}
		class="min-w-11 rounded-control px-2 py-0.5 text-center text-xl tabular-nums font-semibold pv-focus {part === kind ? 'bg-muted text-foreground' : 'text-muted-foreground hover:bg-muted'}"
		onclick={() => (part = kind)}
	>
		{chosen ? pad(value) : '--'}
	</button>
{/snippet}

<div class="w-56">
	<div class="mb-2 flex h-9 items-center justify-center gap-1">
		{@render partButton('hour', hour)}
		<span class="text-xl font-semibold text-muted-foreground" aria-hidden="true">:</span>
		{@render partButton('minute', minute)}
	</div>
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions (the marks take the focus) -->
	<div
		bind:this={faceEl}
		role="group"
		aria-label={part === 'hour' ? m['datePicker.hours']() : m['datePicker.minutes']()}
		class="relative h-56 w-56 rounded-full bg-muted"
		onkeydown={handleKeydown}
	>
		{#if chosen}
			<svg class="pointer-events-none absolute inset-0 h-full w-full text-ink" viewBox="0 0 100 100" aria-hidden="true">
				<circle cx="50" cy="50" r="1.5" fill="currentColor" />
				<line x1="50" y1="50" x2="50" y2={50 - handLength} stroke="currentColor" stroke-width="1" transform="rotate({handAngle} 50 50)" />
			</svg>
		{/if}
		{#each values[part] as value, index (`${part}-${value}`)}
			<button
				type="button"
				tabindex={value === focusable ? 0 : -1}
				aria-label={label(part, value)}
				aria-pressed={chosen && value === current}
				style={position(value, index)}
				class="num absolute flex h-8 w-8 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full pv-focus {part === 'hour' && value >= POSITIONS
					? 'text-xs'
					: 'text-sm'} {chosen && value === current ? 'bg-ink font-semibold text-ink-foreground' : 'text-foreground hover:bg-card'}"
				onclick={() => pick(value)}
			>
				{pad(value)}
			</button>
		{/each}
	</div>
</div>
