<script lang="ts">
	/**
	 * Shared modal shell on a native `<dialog>`. The panel is viewport-capped
	 * and scrolls its body so long forms keep their actions reachable. The
	 * blurred backdrop preserves depth on the warm page ground.
	 */
	import type { Snippet } from 'svelte';
	import type { Action } from 'svelte/action';
	import { focusTrap } from './focus-trap';

	type DialogSize = 'sm' | 'md' | 'lg' | 'xl';

	interface Props {
		open?: boolean;
		labelledBy: string;
		onClose: () => void;
		size?: DialogSize;
		/** 'side' renders a full-height drawer on the right (full width on phones). */
		placement?: 'center' | 'side';
		/** Pinned action row below the scrolling body. */
		footer?: Snippet;
		children: Snippet;
	}

	let {
		open = $bindable(false),
		labelledBy,
		onClose,
		size = 'md',
		placement = 'center',
		footer,
		children
	}: Props = $props();

	const sizeClasses: Record<DialogSize, string> = {
		sm: 'max-w-sm',
		md: 'max-w-md',
		lg: 'max-w-lg',
		xl: 'max-w-2xl'
	};

	function handleKeydown(event: KeyboardEvent): void {
		if (event.key === 'Escape') {
			event.preventDefault();
			onClose();
		}
	}

	// Native modal: top layer (no portal, no clipping ancestor), inert page
	// behind, ::backdrop. The page itself still scrolls in some browsers, so
	// the root overflow is locked while open.
	// shortcut: one saved overflow value, so two stacked dialogs closing out of
	// order could restore too early; add a counter if dialogs ever nest.
	const showModal = ((node: HTMLDialogElement) => {
		const previousOverflow = document.documentElement.style.overflow;
		document.documentElement.style.overflow = 'hidden';
		if (typeof node.showModal === 'function' && !node.open) node.showModal();
		return {
			destroy() {
				document.documentElement.style.overflow = previousOverflow;
				if (node.open) node.close();
			}
		};
	}) satisfies Action<HTMLDialogElement>;
</script>

{#if open}
	<!-- The dialog element fills the viewport transparently: a click that lands
	     on it (not on the panel) is a backdrop click. -->
	<dialog
		class="pv-dialog m-0 flex h-full max-h-none w-full max-w-none overflow-y-auto bg-transparent {placement === 'side'
			? 'items-stretch justify-end p-0 sm:p-2'
			: 'items-center justify-center p-4'}"
		aria-labelledby={labelledBy}
		onclick={(event) => {
			if (event.target === event.currentTarget) onClose();
		}}
		oncancel={(event) => {
			event.preventDefault();
			onClose();
		}}
		onkeydown={handleKeydown}
		use:showModal
	>
		<div
			class="dialog-fade-in flex w-full {sizeClasses[size]} {placement === 'side'
				? 'h-full max-h-none sm:rounded-xl'
				: 'max-h-[calc(100svh-2rem)] rounded-xl'} flex-col overflow-hidden border border-border bg-card text-card-foreground shadow-overlay"
			tabindex="-1"
			use:focusTrap
		>
			<div class="min-h-0 flex-1 overflow-y-auto p-6">
				{@render children()}
			</div>
			{#if footer}
				<div
					class="flex flex-wrap items-center justify-end gap-2 border-t border-border bg-muted/40 px-6 py-4"
				>
					{@render footer()}
				</div>
			{/if}
		</div>
	</dialog>
{/if}
