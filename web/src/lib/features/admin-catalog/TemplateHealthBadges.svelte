<script lang="ts">
	/**
	 * TemplateHealthBadges - the warning chips on a template row. Each chip
	 * names its problem in words, so the row never relies on colour alone.
	 */
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import type { TemplateWarning } from './template-view';

	interface Props {
		warnings: TemplateWarning[];
	}

	let { warnings }: Props = $props();

	const LABELS: Record<TemplateWarning, () => string> = {
		storage: () => m['admin.templates.warningStorage'](),
		description: () => m['admin.templates.noDescription'](),
		agent: () => m['admin.templates.warningAgent']()
	};
</script>

{#if warnings.length > 0}
	<span class="inline-flex flex-wrap items-center gap-1" role="group" aria-label={m['admin.templates.warningsGroup']()}>
		{#each warnings as warning (warning)}
			<Pill tone="warn" dot={false} label={LABELS[warning]()} data-testid="template-warning-{warning}" />
		{/each}
	</span>
{/if}
