<script lang="ts">
	/**
	 * NewLeaseHint - says up front that a machine about to be created or
	 * duplicated will expire, and when. Renders nothing without leases.
	 */
	import CalendarIcon from '#lib/shared/ui/icons/CalendarIcon.svelte';
	import { newLeaseHint } from './lease';

	let { leaseDays, graceDays }: { leaseDays: number | undefined; graceDays: number | undefined } = $props();

	const hint = $derived(newLeaseHint(leaseDays, graceDays));
</script>

{#if hint}
	<p class="flex items-start gap-2 rounded-lg border border-border bg-muted/40 p-3 text-sm text-muted-foreground" data-testid="new-lease-hint">
		<CalendarIcon class="mt-0.5 h-4 w-4 shrink-0" />
		{hint}
	</p>
{/if}
