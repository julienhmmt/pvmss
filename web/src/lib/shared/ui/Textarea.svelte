<script lang="ts">
	/**
	 * Shared multiline input with monospace, character-count, and auto-grow
	 * variants for technical content.
	 */
	import type { Attachment } from 'svelte/attachments';
	import { focusOnMount } from './focus-on-mount';

	interface Props {
		id?: string | undefined;
		value: string;
		rows?: number;
		minRows?: number;
		maxRows?: number;
		mono?: boolean;
		placeholder?: string;
		describedBy?: string | undefined;
		invalid?: boolean;
		required?: boolean;
		disabled?: boolean;
		readonly?: boolean;
		maxLength?: number;
		showCount?: boolean;
		autoGrow?: boolean;
		name?: string;
		class?: string;
		/** Called when Cmd/Ctrl+Enter is pressed inside the textarea. */
		onCmdEnter?: () => void;
		/** Called when Escape is pressed inside the textarea. */
		onEscape?: () => void;
		/** Focus the textarea when it mounts (inline-edit flows). */
		focusOnMount?: boolean;
		[key: string]: unknown;
	}

	let {
		id,
		value = $bindable(''),
		rows = 4,
		minRows = 3,
		maxRows = 12,
		mono = false,
		placeholder,
		describedBy,
		invalid = false,
		required = false,
		disabled = false,
		readonly = false,
		maxLength,
		showCount = false,
		autoGrow = false,
		name,
		class: klass = '',
		onCmdEnter,
		onEscape,
		focusOnMount: shouldFocusOnMount = false,
		...rest
	}: Props = $props();

	const strValue = $derived(value ?? '');
	const count = $derived(strValue.length);

	function handleKeydown(event: KeyboardEvent): void {
		if (onEscape && event.key === 'Escape') {
			event.preventDefault();
			onEscape();
		}
		if (onCmdEnter && (event.metaKey || event.ctrlKey) && event.key === 'Enter') {
			event.preventDefault();
			onCmdEnter();
		}
	}

	/** Svelte attachment: grow the textarea to fit its content, clamped to maxRows. */
	const autogrow =
		(enabled: boolean): Attachment<HTMLTextAreaElement> =>
		(node) => {
			const minPx = minRows * 1.25 * 16;
			const maxPx = maxRows * 1.25 * 16;
			const resize = (): void => {
				if (!enabled) return;
				node.style.height = 'auto';
				node.style.height = `${Math.min(Math.max(node.scrollHeight, minPx), maxPx)}px`;
			};
			resize();
			node.addEventListener('input', resize);
			return () => node.removeEventListener('input', resize);
		};
</script>

<div class="grid gap-1 {klass}">
	<textarea
		{id}
		{name}
		class="pv-input resize-y {mono ? 'font-mono text-xs' : ''}"
		{rows}
		{placeholder}
		{required}
		{disabled}
		{readonly}
		maxlength={maxLength}
		aria-invalid={invalid ? 'true' : undefined}
		aria-describedby={describedBy}
		bind:value
		{@attach autogrow(autoGrow)}
		{@attach focusOnMount(shouldFocusOnMount)}
		onkeydown={handleKeydown}
		{...rest}
	></textarea>
	{#if showCount && maxLength}
		<p class="flex justify-end text-xs text-muted-foreground-subtle">{count}/{maxLength}</p>
	{/if}
</div>
