<script lang="ts">
	/**
	 * Shared checkbox primitive. `warning` marks security-sensitive or risky
	 * options as cautions; the native input stays inside the label for
	 * keyboard and screen-reader behaviour.
	 */
	type Variant = 'default' | 'warning';

	interface Props {
		/** Inline label text. */
		label: string;
		checked: boolean;
		/** Called with the new checked state. Optional when using bind:checked only. */
		onToggle?: (checked: boolean) => void;
		hint?: string;
		variant?: Variant;
		id?: string;
		describedBy?: string | undefined;
		invalid?: boolean;
		disabled?: boolean;
		class?: string;
		[key: string]: unknown;
	}

	let {
		label,
		checked = $bindable(false),
		onToggle,
		hint,
		variant = 'default',
		id,
		describedBy,
		invalid = false,
		disabled = false,
		class: klass = '',
		...rest
	}: Props = $props();

	function handleChange(event: Event): void {
		const target = event.currentTarget as HTMLInputElement;
		checked = target.checked;
		onToggle?.(checked);
	}

	const rowClass = $derived(
		variant === 'warning'
			? 'rounded-xl border border-warning-soft-border bg-warning-soft/60 px-3 py-2.5'
			: ''
	);
</script>

<label class="flex items-start gap-2 text-sm {rowClass} {klass}">
	<input
		{id}
		type="checkbox"
		{checked}
		{disabled}
		class="mt-0.5 h-4 w-4 rounded accent-primary pv-focus"
		aria-invalid={invalid ? 'true' : undefined}
		aria-describedby={describedBy}
		onchange={handleChange}
		{...rest}
	/>
	<span class="grid gap-0.5">
		<span class="font-medium text-foreground">{label}</span>
		{#if hint}
			<span class="text-xs text-muted-foreground">{hint}</span>
		{/if}
	</span>
</label>
