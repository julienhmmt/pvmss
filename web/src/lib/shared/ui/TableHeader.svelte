<script lang="ts" generics="C extends string">
	/**
	 * Admin table `<th>` with optional sorting and tooltip. The generic `C`
	 * keeps `column` typed as the caller's sort-column union. Cell chrome
	 * comes from `.pv-table thead th`; SortButton reserves arrow width so
	 * sorting does not reflow the column.
	 */
	import Tooltip from './Tooltip.svelte';
	import InfoIcon from './icons/InfoIcon.svelte';
	import SortButton from './SortButton.svelte';

	interface Props {
		text: string;
		tooltip?: string;
		column?: C;
		activeColumn?: string;
		sortDir?: 'asc' | 'desc';
		onSort?: (column: C) => void;
		/** Right-align the column - for figures and action columns. */
		numeric?: boolean;
		class?: string;
	}

	let {
		text,
		tooltip,
		column,
		activeColumn = '',
		sortDir = 'asc',
		onSort,
		numeric = false,
		class: className = ''
	}: Props = $props();

	const hasColumn = $derived(column !== undefined && column !== '');
	const isActive = $derived(hasColumn && activeColumn === column);
	const ariaSort = $derived(isActive ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none');
	const sortable = $derived(hasColumn && onSort !== undefined);
</script>

<th class="{numeric ? 'num' : ''} {className}" aria-sort={sortable ? ariaSort : undefined}>
	<span class="inline-flex items-center gap-1">
		{#if sortable && column}
			<SortButton
				label={text}
				active={isActive}
				direction={sortDir}
				onclick={() => onSort?.(column)}
			/>
		{:else}
			{text}
		{/if}
		{#if tooltip}
			<Tooltip text={tooltip}>
				<InfoIcon class="h-3.5 w-3.5 text-muted-foreground" />
			</Tooltip>
		{/if}
	</span>
</th>
