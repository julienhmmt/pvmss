<script lang="ts">
	import PrivateNetworks from '#lib/features/vms/PrivateNetworks.svelte';
	import { onMount, onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { setVmListContext } from '#lib/features/vms/list.svelte.js';
	import { setVmBulkContext } from '#lib/features/vms/bulk.svelte.js';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import MachineList from '#lib/features/vms/MachineList.svelte';
	import VmBulkActionBar from '#lib/features/vms/VmBulkActionBar.svelte';
	import ClusterSelector from '#lib/shared/ui/ClusterSelector.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import { fetchClusterOptions, pinnedClusterOptions, type ClusterOption } from '#lib/shared/clusters.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';
	import { m } from '#lib/paraglide/messages.js';

	// Wiring only: the list state, URL sync, and rendering all live in
	// #lib/features/vms (FR-010) - this page just picks the scope.
	let clusterOptions = $state<ClusterOption[]>([]);
	const session = getSessionContext();

	const vmListStore = setVmListContext({
		scope: 'mine',
		initialQuery: page.url.search,
		navigate: (queryString: string) => {
			// resolve() only accepts route literals, so the query string is
			// appended after the typed route resolution - no `as '/vms'` cast.
			const base = resolve('/vms');
			const target = queryString === '' ? base : `${base}?${queryString}`;
			void goto(target, {
				replace: true,
				reset: false
			});
		}
	});
	const vmBulk = setVmBulkContext();

	let offTaskOk: (() => void) | null = null;
	let offVisible: (() => void) | null = null;

	async function loadPage(): Promise<void> {
		try {
			clusterOptions = pinnedClusterOptions(await fetchClusterOptions(), session.principal);
		} catch {
			clusterOptions = [];
		}
		await vmListStore.load();
	}

	onMount(() => {
		void loadPage();
		offTaskOk = getTaskTrayContext().onTaskOk((task) => {
			void vmListStore.loadAfterTask(task);
			vmBulk.clearResult();
		});
		offVisible = onVisibleRefresh(() => void vmListStore.refreshIfStale());
	});
	onDestroy(() => {
		vmListStore.dispose();
		offTaskOk?.();
		offVisible?.();
	});
</script>

<svelte:head>
	<title>{m['vms.list.title']()}</title>
</svelte:head>

<section class="w-full">
	<PageHeader
		title={m['vms.list.calmHeading']()}
		eyebrow={m['vms.list.eyebrow']()}
		description={m['vms.list.description']()}
		focusTarget
	>
		{#snippet actions()}
			<div class="flex flex-wrap items-center gap-2">
				{#if clusterOptions.length > 1}
					<ClusterSelector options={clusterOptions} value={vmListStore.cluster} onChange={(value) => vmListStore.setCluster(value)} includeAll id="vm-cluster-filter" />
				{/if}
				<Button
					variant="secondary"
					size="md"
					disabled={vmListStore.loading}
					onclick={() => void vmListStore.load()}
				>
					{vmListStore.loading ? m['common.refreshing']() : m['common.refresh']()}
				</Button>
				<!-- The empty state carries its own create call to action. -->
				{#if !session.creationBlocked && !vmListStore.noneOwned}
					<ButtonLink href={resolve('/vms/create')} data-testid="vm-create-link">
						<svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
							<line x1="12" y1="5" x2="12" y2="19" />
							<line x1="5" y1="12" x2="19" y2="12" />
						</svg>
						{m['vms.list.createAction']()}
					</ButtonLink>
				{/if}
			</div>
		{/snippet}
	</PageHeader>

	<VmBulkActionBar />
	<MachineList />
	{#if session.principal?.pool && !session.isAdmin}
		<PrivateNetworks />
	{/if}
</section>
