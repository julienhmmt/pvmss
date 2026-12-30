<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';
	import type { VmQuota } from '#lib/features/vms/list.svelte.js';

	let { quota }: { quota?: Partial<VmQuota> | null | undefined } = $props();
</script>

{#snippet usage(unit: string, used = 0, limit = 0)}
	{#if limit > 0}
		<p class="text-xs text-muted-foreground tabular-nums">
			{m['quota.resources']({ unit, used, left: Math.max(0, limit - used) })}
		</p>
	{/if}
{/snippet}

{@render usage('vCPU', quota?.usedVcpus, quota?.maxPoolVcpus)}
{@render usage('RAM (GiB)', (quota?.usedMemoryMB ?? 0) / 1024, (quota?.maxPoolMemoryMB ?? 0) / 1024)}
