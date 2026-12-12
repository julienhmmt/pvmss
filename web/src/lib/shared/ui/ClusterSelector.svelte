<script lang="ts">
	/**
	 * Cluster picker for page headers. `includeAll` is a selectable option
	 * rather than Select's disabled placeholder because "all clusters" is a
	 * real value, not a prompt.
	 */
	import type { ClusterOption } from '#lib/shared/clusters.js';
	import { m } from '#lib/paraglide/messages.js';
	import Select from './Select.svelte';

	interface Props {
		options: readonly ClusterOption[];
		value: string;
		onChange: (value: string) => void;
		id?: string;
		label?: string;
		includeAll?: boolean;
		disabled?: boolean;
	}

	let { options, value, onChange, id = 'cluster-selector', label = m['common.cluster'](), includeAll = false, disabled = false }: Props = $props();

	const selectOptions = $derived([
		...(includeAll ? [{ value: '', label: m['common.allClusters']() }] : []),
		...options.map((option) => ({ value: option.name, label: option.displayName || option.name }))
	]);

	function handleChange(event: Event): void {
		onChange((event.currentTarget as HTMLSelectElement).value);
	}
</script>

{#if options.length > 1}
	<div class="flex items-center gap-2">
		<label for={id} class="text-xs font-semibold tracking-[0.08em] text-muted-foreground-subtle uppercase">{label}</label>
		<Select {id} {value} options={selectOptions} onchange={handleChange} {disabled} strong class="w-auto min-w-[11rem]" />
	</div>
{/if}
