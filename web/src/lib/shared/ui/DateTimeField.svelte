<script lang="ts">
	/**
	 * Date and time field in the interface language: type it, or open a
	 * calendar and a grid of hours and minutes. `value` is text for `parseDateTimeInput`, so the
	 * caller still validates it. The popup sits in the top layer through the
	 * Popover API, which keeps it usable and unclipped inside a Dialog.
	 */
	import type { Attachment } from 'svelte/attachments';
	import { m } from '#lib/paraglide/messages.js';
	import { nextHour, withTime } from '#lib/shared/calendar.js';
	import { dateTimeInputPattern, formatDateTimeInput, parseDateTimeInput } from '#lib/shared/format-date.js';
	import Button from './Button.svelte';
	import CalendarGrid from './CalendarGrid.svelte';
	import TimeGrid from './TimeGrid.svelte';
	import CalendarIcon from './icons/CalendarIcon.svelte';
	import TextField from './TextField.svelte';

	interface Props {
		id: string;
		/** Names the popup and its button. */
		label: string;
		value: string;
		describedBy?: string | undefined;
		invalid?: boolean;
		/** Where the popup opens while the field is empty; the next full hour by default. */
		fallback?: Date | null;
	}

	let { id, label, value = $bindable(''), describedBy, invalid = false, fallback = null }: Props = $props();

	const TRIGGER_GAP = 4;
	const VIEWPORT_MARGIN = 8;
	const pattern = dateTimeInputPattern();

	let open = $state(false);
	let wrapperEl: HTMLElement | null = $state(null);
	let triggerEl: HTMLButtonElement | null = $state(null);

	const selected = $derived(parseDateTimeInput(value));
	const draft = $derived(selected ?? fallback ?? nextHour());

	function close(returnFocus = true): void {
		if (!open) return;
		open = false;
		if (returnFocus) triggerEl?.focus();
	}

	function selectTime(hour: number, minute: number): void {
		value = formatDateTimeInput(withTime(draft, new Date(2000, 0, 1, hour, minute)));
	}

	function clear(): void {
		value = '';
		close();
	}

	function handleKeydown(event: KeyboardEvent): void {
		if (event.key !== 'Escape' || !open) return;
		// Closes the popup only, not the dialog around it.
		event.preventDefault();
		event.stopPropagation();
		close();
	}

	function handleFocusOut(event: FocusEvent): void {
		const target = event.relatedTarget;
		if (!(target instanceof Node) || !wrapperEl || wrapperEl.contains(target)) return;
		// Safari does not focus a clicked button: the focus goes to a container
		// around the field instead, which is not leaving it.
		if (!target.contains(wrapperEl)) close(false);
	}

	const popup: Attachment<HTMLElement> = (node) => {
		const place = (): void => {
			if (!triggerEl) return;
			const rect = triggerEl.getBoundingClientRect();
			const { offsetWidth: width, offsetHeight: height } = node;
			const below = rect.bottom + TRIGGER_GAP;
			const above = rect.top - TRIGGER_GAP - height;
			const lowest = Math.max(VIEWPORT_MARGIN, window.innerHeight - VIEWPORT_MARGIN - height);
			const top = below <= lowest || above < VIEWPORT_MARGIN ? Math.min(below, lowest) : above;
			const left = Math.max(VIEWPORT_MARGIN, Math.min(rect.right - width, window.innerWidth - VIEWPORT_MARGIN - width));
			node.style.top = `${top}px`;
			node.style.left = `${left}px`;
		};
		const dismiss = (event: PointerEvent): void => {
			if (!wrapperEl?.contains(event.target as Node)) close(false);
		};
		if (typeof node.showPopover === 'function') node.showPopover();
		place();
		node.querySelector<HTMLElement>('[role="grid"] button[tabindex="0"]')?.focus({ preventScroll: true });
		window.addEventListener('pointerdown', dismiss);
		window.addEventListener('resize', place);
		window.addEventListener('scroll', place, true);
		return () => {
			window.removeEventListener('pointerdown', dismiss);
			window.removeEventListener('resize', place);
			window.removeEventListener('scroll', place, true);
		};
	};
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (Escape and focus of the controls inside) -->
<div bind:this={wrapperEl} class="flex gap-2" onkeydown={handleKeydown} onfocusout={handleFocusOut}>
	<TextField {id} {describedBy} {invalid} class="min-w-0 flex-1" placeholder={pattern} autocomplete="off" bind:value />
	<button
		bind:this={triggerEl}
		type="button"
		aria-label={m['datePicker.open']({ label })}
		aria-haspopup="dialog"
		aria-expanded={open}
		class="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-control border border-muted-foreground-subtle/50 bg-card text-foreground transition-colors pv-focus hover:border-muted-foreground-subtle hover:bg-muted"
		onclick={() => (open ? close() : (open = true))}
	>
		<CalendarIcon />
	</button>
	{#if open}
		<div
			{@attach popup}
			popover="manual"
			role="dialog"
			tabindex="-1"
			aria-label={label}
			class="fixed inset-auto m-0 max-h-[calc(100svh-1rem)] max-w-[calc(100vw-1rem)] overflow-y-auto rounded-xl border border-border bg-card p-4 text-card-foreground shadow-overlay"
		>
			<div class="flex flex-col items-center gap-4 sm:flex-row sm:items-start sm:gap-6">
				<CalendarGrid {selected} initial={draft} onSelect={(day) => (value = formatDateTimeInput(withTime(day, draft)))} />
				<TimeGrid hour={draft.getHours()} minute={draft.getMinutes()} chosen={selected !== null} onSelect={selectTime} />
			</div>
			<div class="mt-4 flex justify-end gap-2 border-t border-border pt-3">
				<Button variant="ghost" size="sm" onclick={clear}>{m['datePicker.clear']()}</Button>
				<Button size="sm" onclick={() => close()}>{m['datePicker.done']()}</Button>
			</div>
		</div>
	{/if}
</div>
