<script lang="ts">
	/**
	 * One month of clickable days. Arrow keys move by day and week, Home and
	 * End within the week, Page Up and Page Down by month.
	 */
	import { tick, untrack } from 'svelte';
	import { getLocale } from '#lib/paraglide/runtime.js';
	import { m } from '#lib/paraglide/messages.js';
	import { addDays, addMonths, firstWeekday, isSameDay, monthWeeks } from '#lib/shared/calendar.js';
	import ChevronDownIcon from './icons/ChevronDownIcon.svelte';

	interface Props {
		/** The chosen day; null when none is. */
		selected: Date | null;
		/** Where the calendar opens. */
		initial: Date;
		onSelect: (day: Date) => void;
	}

	let { selected, initial, onSelect }: Props = $props();

	const locale = getLocale();
	const monthFormat = new Intl.DateTimeFormat(locale, { month: 'long', year: 'numeric' });
	const dayFormat = new Intl.DateTimeFormat(locale, { dateStyle: 'full' });
	const weekdayFormat = new Intl.DateTimeFormat(locale, { weekday: 'short' });
	const today = new Date();

	let cursor = $state.raw(untrack(() => initial));
	let gridEl: HTMLElement | null = $state(null);
	const weeks = $derived(monthWeeks(cursor));

	async function moveFocus(day: Date): Promise<void> {
		cursor = day;
		await tick();
		gridEl?.querySelector<HTMLElement>('button[tabindex="0"]')?.focus();
	}

	function handleKeydown(event: KeyboardEvent): void {
		const column = (cursor.getDay() - firstWeekday() + 7) % 7;
		const moves: Record<string, () => Date> = {
			ArrowLeft: () => addDays(cursor, -1),
			ArrowRight: () => addDays(cursor, 1),
			ArrowUp: () => addDays(cursor, -7),
			ArrowDown: () => addDays(cursor, 7),
			Home: () => addDays(cursor, -column),
			End: () => addDays(cursor, 6 - column),
			PageUp: () => addMonths(cursor, -1),
			PageDown: () => addMonths(cursor, 1)
		};
		const move = moves[event.key];
		if (!move) return;
		event.preventDefault();
		void moveFocus(move());
	}

	function select(day: Date): void {
		cursor = day;
		onSelect(day);
	}

	function dayClass(day: Date): string {
		if (selected && isSameDay(day, selected)) return 'bg-ink font-semibold text-ink-foreground';
		const tone = day.getMonth() === cursor.getMonth() ? 'text-foreground' : 'text-muted-foreground';
		return `${tone} hover:bg-muted ${isSameDay(day, today) ? 'font-semibold ring-1 ring-inset ring-muted-foreground-subtle' : ''}`;
	}
</script>

{#snippet monthButton(label: string, months: number, rotation: string)}
	<button
		type="button"
		aria-label={label}
		class="inline-flex h-9 w-9 items-center justify-center rounded-control text-muted-foreground pv-focus hover:bg-muted hover:text-foreground"
		onclick={() => (cursor = addMonths(cursor, months))}
	>
		<ChevronDownIcon class="h-4 w-4 {rotation}" />
	</button>
{/snippet}

<div class="w-63">
	<div class="mb-1 flex items-center justify-between">
		{@render monthButton(m['datePicker.previousMonth'](), -1, 'rotate-90')}
		<p class="text-sm font-semibold first-letter:uppercase" aria-live="polite">{monthFormat.format(cursor)}</p>
		{@render monthButton(m['datePicker.nextMonth'](), 1, '-rotate-90')}
	</div>
	<table bind:this={gridEl} role="grid" aria-label={monthFormat.format(cursor)} class="border-collapse" onkeydown={handleKeydown}>
		<thead>
			<tr>
				{#each weeks[0] ?? [] as day (day.getDay())}
					<th scope="col" class="h-8 w-9 text-center text-xs font-medium text-muted-foreground">{weekdayFormat.format(day)}</th>
				{/each}
			</tr>
		</thead>
		<tbody>
			{#each weeks as week (week[0]?.getTime())}
				<tr>
					{#each week as day (day.getTime())}
						<td role="gridcell" class="p-0" aria-selected={selected !== null && isSameDay(day, selected)}>
							<button
								type="button"
								tabindex={isSameDay(day, cursor) ? 0 : -1}
								aria-label={dayFormat.format(day)}
								aria-current={isSameDay(day, today) ? 'date' : undefined}
								class="num flex h-9 w-9 items-center justify-center rounded-control text-sm pv-focus {dayClass(day)}"
								onclick={() => select(day)}
							>
								{day.getDate()}
							</button>
						</td>
					{/each}
				</tr>
			{/each}
		</tbody>
	</table>
</div>
