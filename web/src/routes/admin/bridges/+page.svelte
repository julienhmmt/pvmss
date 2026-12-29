<script lang="ts">
	import PrivateNetworks from '#lib/features/vms/PrivateNetworks.svelte';
	import { onMount, onDestroy } from 'svelte';
	import { setAdminCatalogContext } from '#lib/features/admin-catalog/admin-catalog.svelte.js';
	import BridgesTable from '#lib/features/admin-catalog/BridgesTable.svelte';
	import CatalogListStates from '#lib/features/admin-catalog/CatalogListStates.svelte';
	import CatalogToolbar from '#lib/features/admin-catalog/CatalogToolbar.svelte';
	import IpRangesCard from '#lib/features/admin-catalog/IpRangesCard.svelte';
	import RemoveApprovalDialog from '#lib/features/admin-catalog/RemoveApprovalDialog.svelte';
	import ClusterSelector from '#lib/shared/ui/ClusterSelector.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Pagination from '#lib/shared/ui/Pagination.svelte';
	import { createPagination } from '#lib/shared/ui/list-pager.svelte.js';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = setAdminCatalogContext();
	const toast = getToastContext();
	const pager = createPagination('bridges', () => store.filteredBridges);

	let offVisible: (() => void) | undefined;

	onMount(() => {
		void store.loadAll();
		offVisible = onVisibleRefresh(() => void store.refreshIfStale());
	});
	onDestroy(() => offVisible?.());

	async function handleToggle(node: string, name: string, enabled: boolean): Promise<void> {
		try {
			await store.toggleBridge(node, name, enabled);
			toast.success(
				enabled ? m['admin.bridges.enabledSuccess']({ name, node }) : m['admin.bridges.disabledSuccess']({ name, node })
			);
		} catch {
			toast.error(m['admin.catalog.toggleBridgeError']());
		}
	}

	async function handleRemove(node: string, name: string): Promise<void> {
		try {
			await store.removeBridge(node, name);
			toast.success(m['admin.bridges.removeSuccess']({ name, node }));
		} catch {
			toast.error(m['admin.catalog.removeBridgeError']());
		}
	}
	let removeTarget = $state<{ node: string; name: string } | null>(null);

	function confirmRemove(): void {
		const target = removeTarget;
		removeTarget = null;
		if (target) void handleRemove(target.node, target.name);
	}
</script>

<svelte:head>
	<title>{m['admin.bridges.title']()}</title>
</svelte:head>

<PageHeader title={m['admin.bridges.heading']()} eyebrow={m['chrome.adminNav.infrastructure']()}>
	{#snippet actions()}
		<ClusterSelector
			options={store.clusterOptions}
			value={store.cluster}
			onChange={(value) => store.setCluster(value)}
			id="bridges-cluster"
		/>
	{/snippet}
</PageHeader>

<CatalogListStates
	loading={store.loading}
	error={store.error}
	toggleError={store.toggleError}
	onRetry={() => void store.loadAll()}
	columns={5}
	totalCount={store.bridges.length}
	filteredCount={store.filteredBridges.length}
	loadedLabel={m['admin.bridges.bridgesLoaded']({ count: store.filteredBridges.length })}
	emptyTitle={m['admin.bridges.emptyTitle']()}
	emptyDescription={m['admin.bridges.emptyDescription']()}
	emptyActionLabel={m['admin.bridges.emptyAction']()}
	noMatchTitle={m['admin.bridges.noMatchTitle']()}
	noMatchDescription={m['admin.bridges.noMatchDescription']()}
	resetLabel={m['admin.bridges.resetFilters']()}
	onResetFilters={() => store.resetBridgeFilters()}
>
	<TableCard>
		{#snippet toolbar()}
			<CatalogToolbar {store} kind="bridges" />
		{/snippet}
		<BridgesTable
			bridges={pager.rows}
			toggling={store.toggling}
			onToggle={(n, name, e) => void handleToggle(n, name, e)}
			onRemove={(n, name) => (removeTarget = { node: n, name })}
			sortBy={store.bridgeSortBy}
			sortDir={store.bridgeSortDir}
			onSort={(column) => store.setBridgeSort(column)}
		/>
		{#snippet footer()}
			<Pagination {pager} />
		{/snippet}
	</TableCard>
</CatalogListStates>

{#if store.cluster}
	{#key store.cluster}
		<PrivateNetworks cluster={store.cluster} onChange={() => store.loadAll()} />
	{/key}
{/if}
<IpRangesCard cluster={store.cluster} bridges={store.bridges.map((bridge) => bridge.name)} />

<RemoveApprovalDialog
	open={removeTarget !== null}
	name={removeTarget?.name ?? ''}
	onConfirm={confirmRemove}
	onClose={() => (removeTarget = null)}
/>
