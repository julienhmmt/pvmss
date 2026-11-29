<script lang="ts">
	/**
	 * ConfirmDialog - a reusable confirmation dialog, destructive by default.
	 * Wraps Dialog.svelte with a title, message, cancel button, and
	 * confirm button. Used for delete/revoke actions that need an explicit
	 * confirmation step to prevent data loss. Pass `confirmText` to make the
	 * user type it (e.g. the resource name) before confirm is enabled.
	 */
	import Dialog from './Dialog.svelte';
	import Button from './Button.svelte';
	import Alert from './Alert.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		open?: boolean;
		title: string;
		message: string;
		confirmLabel: string;
		cancelLabel: string;
		confirming?: boolean;
		/** Confirm button style; non-destructive confirms (enable, rename) pass "primary". */
		tone?: 'destructive' | 'primary';
		/** When set, confirm stays disabled until the user types this exact text. */
		confirmText?: string;
		/** Inline failure shown above the buttons. */
		error?: string | null;
		testId?: string;
		onConfirm: () => void;
		onClose: () => void;
	}

	let {
		open = $bindable(false),
		title,
		message,
		confirmLabel,
		cancelLabel,
		confirming = false,
		tone = 'destructive',
		confirmText,
		error = null,
		testId,
		onConfirm,
		onClose
	}: Props = $props();

	const TITLE_ID = 'confirm-dialog-title';
	const TYPED_ID = 'confirm-dialog-typed';

	let typed = $state('');
	// Clear the typed text each time the dialog opens so a previous match never carries over.
	$effect(() => {
		if (open) typed = '';
	});
	const blocked = $derived(confirmText !== undefined && typed !== confirmText);
</script>

<Dialog bind:open labelledBy={TITLE_ID} {onClose}>
	<h2 id={TITLE_ID} class="mb-2 text-lg font-semibold">{title}</h2>
	<p class="mb-4 text-sm text-muted-foreground">{message}</p>
	{#if confirmText !== undefined}
		<label for={TYPED_ID} class="mb-1.5 block text-sm">
			{m['common.typeToConfirm']({ name: confirmText })}
		</label>
		<input
			id={TYPED_ID}
			class="pv-input mb-4 w-full font-mono"
			type="text"
			autocomplete="off"
			spellcheck="false"
			bind:value={typed}
			placeholder={confirmText}
			data-testid={testId ? `${testId}-input` : undefined}
		/>
	{/if}
	{#if error}
		<Alert class="mb-4">{error}</Alert>
	{/if}
	<div class="flex justify-end gap-2">
		<Button variant="secondary" disabled={confirming} onclick={onClose}>{cancelLabel}</Button>
		<Button
			variant={tone}
			loading={confirming}
			disabled={blocked}
			onclick={onConfirm}
			data-testid={testId}
		>
			{confirmLabel}
		</Button>
	</div>
</Dialog>
