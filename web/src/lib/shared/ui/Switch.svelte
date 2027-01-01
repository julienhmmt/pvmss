<script lang="ts">
	/**
	 * Accessible role="switch" primitive. The oversized button keeps the
	 * WCAG touch target while the visual track stays compact.
	 */
	interface Props {
		/** Accessible label for the switch. */
		label: string;
		/** Whether the switch is in the "on" position. */
		checked: boolean;
		/** Called when the user toggles the switch. */
		onToggle: () => void;
		/** Disables interaction (e.g. an unreadable template's enable direction). */
		disabled?: boolean;
	}

	let { label, checked, onToggle, disabled = false }: Props = $props();

	function handleClick(): void {
		onToggle();
	}

	function handleKeydown(event: KeyboardEvent): void {
		if (event.key === 'Enter' || event.key === ' ') {
			event.preventDefault();
			onToggle();
		}
	}
</script>

<button
	type="button"
	role="switch"
	aria-checked={checked}
	aria-label={label}
	{disabled}
	onclick={handleClick}
	onkeydown={handleKeydown}
	class="group inline-flex h-6 w-9 shrink-0 justify-center pointer-coarse:min-h-11 pointer-coarse:min-w-11 cursor-pointer items-center rounded-full focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50"
>
	<span
		class={[
			'flex h-5 w-9 items-center rounded-full border border-border transition-colors group-focus-visible:ring-2 group-focus-visible:ring-ring',
			checked ? 'bg-primary dark:bg-primary-solid' : 'bg-input'
		]}
	>
		<span
			class={[
				'pointer-events-none block h-4 w-4 rounded-full shadow-sm transition-transform',
				checked ? 'translate-x-4 bg-primary-foreground' : 'translate-x-0.5 bg-foreground dark:bg-background'
			]}
		></span>
	</span>
</button>
