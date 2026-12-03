<script lang="ts">
	/**
	 * Switch - a small accessible toggle primitive in the same hand-rolled
	 * style as Dialog/Tabs/Menu.
	 * Renders a role="switch" button with aria-checked, keyboard-activatable.
	 * The toggle's own transition is guarded by the global prefers-reduced-
	 * motion rule in app.css (constitution XII).
	 * The button is 24px tall around a 20px track so the touch target clears
	 * WCAG 2.2 target-size while the switch keeps its size on screen.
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
		class="flex h-5 w-9 items-center rounded-full border border-border transition-colors group-focus-visible:ring-2 group-focus-visible:ring-ring"
		class:bg-primary={checked}
		class:bg-input={!checked}
	>
		<span
			class="pointer-events-none block h-4 w-4 rounded-full bg-background shadow-sm transition-transform"
			class:translate-x-4={checked}
			class:translate-x-0.5={!checked}
		></span>
	</span>
</button>
