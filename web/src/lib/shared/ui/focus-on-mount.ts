import { tick } from 'svelte';
import type { Attachment } from 'svelte/attachments';

/**
 * focusOnMount - a Svelte attachment factory that moves focus to the attached element
 * on mount when enabled and no other element is already focused inside it.
 * Useful for focus management on prominent auth/error screens without
 * relying on the HTML autofocus attribute.
 */
export const focusOnMount =
	(enabled: boolean = true): Attachment<HTMLElement> =>
	(node) => {
		if (!enabled) return;
		void tick().then(() => {
			if (document.activeElement !== node && !node.contains(document.activeElement)) {
				node.focus();
			}
		});
	};
