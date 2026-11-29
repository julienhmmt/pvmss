<script lang="ts">
	// Styled file chooser: a primary-looking label wrapping a hidden native input,
	// plus the chosen file name (or a placeholder). Keyboard focus shows on the label.
	interface Props {
		label: string;
		accept: string;
		onchange: (event: Event & { currentTarget: HTMLInputElement }) => void;
		fileName?: string;
		placeholder: string;
		testid?: string;
	}

	let { label, accept, onchange, fileName = '', placeholder, testid }: Props = $props();
</script>

<label class="inline-flex cursor-pointer items-center rounded-control bg-primary-solid px-4 py-2 text-sm font-medium text-primary-foreground focus-within:ring-2 focus-within:ring-ring hover:opacity-90">
	{label}
	<input type="file" {accept} {onchange} class="sr-only" data-testid={testid} />
</label>
<span class="text-sm text-muted-foreground">{fileName || placeholder}</span>
