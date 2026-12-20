<script lang="ts">
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { untrack } from 'svelte';
	import type { AdminPool, CreatedPoolCredentials, PoolLink } from './pools.svelte';
	import { resolve } from '$app/paths';
	import type { ClusterOption } from '#lib/shared/clusters.js';
	import CreatePoolDialog from './CreatePoolDialog.svelte';
	import DeletePoolConfirm from './DeletePoolConfirm.svelte';
	import PoolVmBar from './PoolVmBar.svelte';
	import PoolCredentialsBanner from './PoolCredentialsBanner.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Pagination from '#lib/shared/ui/Pagination.svelte';
	import { createPagination } from '#lib/shared/ui/list-pager.svelte.js';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import TableHeader from '#lib/shared/ui/TableHeader.svelte';
	import ClusterSelector from '#lib/shared/ui/ClusterSelector.svelte';
	import SearchIcon from '#lib/shared/ui/icons/SearchIcon.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import TrashIcon from '#lib/shared/ui/icons/TrashIcon.svelte';
	import { m } from '#lib/paraglide/messages.js';

	const session = getSessionContext();
	const auditor = $derived(session?.role === 'auditor');


	type PoolSortColumn = 'name' | 'total' | 'running' | 'stopped';

	interface Props {
		pools: AdminPool[];
		loading: boolean;
		error: string | null;
		saving: boolean;
		saveError: string | null;
		deleting: string | null;
		deleteError: string | null;
		announce: string | null;
		userDeleteWarning: string | null;
		onDismissUserDeleteWarning: () => void;
		credentials: CreatedPoolCredentials | null;
		clusterOptions: ClusterOption[];
		cluster: string;
		onClusterChange: (value: string) => void;
		onSearch: (value: string) => void;
		onCreate: (name: string, comment: string, link?: PoolLink) => Promise<void>;
		onDelete: (name: string) => Promise<void>;
		onDismissCredentials: () => void;
		/** Open the create dialog on arrival (dashboard quick action). */
		startCreating?: boolean;
	}

	let {
		pools,
		loading,
		error,
		saving,
		saveError,
		deleteError,
		deleting,
		announce,
		userDeleteWarning,
		onDismissUserDeleteWarning,
		credentials,
		clusterOptions,
		cluster,
		onClusterChange,
		onSearch,
		onCreate,
		onDelete,
		onDismissCredentials,
		startCreating = false
	}: Props = $props();
	let search = $state('');
	let showCreate = $state(untrack(() => startCreating && !auditor));
	let deleteName = $state<string | null>(null);
	let sortBy = $state<PoolSortColumn>('name');
	let sortDir = $state<'asc' | 'desc'>('asc');

	let createMode = $state<'new' | 'link'>('new');

	function openCreate(mode: 'new' | 'link' = 'new'): void {
		createMode = mode;
		showCreate = true;
	}

	function closeCreate(): void {
		showCreate = false;
	}

	function openDelete(name: string): void {
		deleteName = name;
	}

	function closeDelete(): void {
		deleteName = null;
	}

	async function confirmDelete(): Promise<void> {
		if (deleteName) {
			try {
				await onDelete(deleteName);
				deleteName = null;
			} catch {
				// error is set on the store; dialog stays open
			}
		}
	}

	function handleSort(column: PoolSortColumn): void {
		if (sortBy === column) {
			sortDir = sortDir === 'asc' ? 'desc' : 'asc';
		} else {
			sortBy = column;
			sortDir = 'asc';
		}
	}

	function sortPools(list: AdminPool[], by: PoolSortColumn, dir: 'asc' | 'desc'): AdminPool[] {
		const sorted = [...list];
		sorted.sort((a, b) => {
			let cmp = 0;
			switch (by) {
				case 'name':
					cmp = a.name.localeCompare(b.name);
					break;
				case 'total':
					cmp = a.total - b.total;
					break;
				case 'running':
					cmp = a.running - b.running;
					break;
				case 'stopped':
					cmp = a.stopped - b.stopped;
					break;
			}
			if (cmp !== 0) return cmp;
			return a.name.localeCompare(b.name);
		});
		return dir === 'desc' ? sorted.reverse() : sorted;
	}

	function resetFilters(): void {
		search = '';
		onSearch('');
		sortBy = 'name';
		sortDir = 'asc';
	}

	const pager = createPagination('pools', () => filteredPools);

	const filteredPools = $derived(
		sortPools(
			pools.filter((pool) => pool.managed),
			sortBy,
			sortDir
		)
	);

	const resultCountText = $derived(
		filteredPools.length === 1
			? m['admin.pools.resultCountSingular']({ count: 1 })
			: m['admin.pools.resultCount']({ count: filteredPools.length })
	);

	const hasFilters = $derived(search !== '' || sortBy !== 'name' || sortDir !== 'asc');

	function emptyTitle(): string {
		return search !== '' ? m['admin.pools.noSearchResults']() : m['admin.pools.noPools']();
	}

	function updateSearch(event: Event & { currentTarget: HTMLInputElement }): void {
		const value = event.currentTarget.value;
		search = value;
		onSearch(value);
	}
</script>

<svelte:head>
	<title>{m['admin.pools.pageTitle']()}</title>
</svelte:head>

<div class="sr-only" role="status" aria-live="polite">{announce ?? ''}</div>

<PageHeader title={m['admin.pools.heading']()} eyebrow={m['chrome.adminNav.usersAndLimits']()} description={m['admin.pools.description']()}>
	{#snippet actions()}
		<ClusterSelector options={clusterOptions} value={cluster} onChange={onClusterChange} id="pools-cluster" />
		{#if !auditor}
			<Button variant="secondary" onclick={() => openCreate('link')}>{m['admin.pools.grant']()}</Button>
			<Button data-shortcut="new" onclick={() => openCreate()}>{m['admin.pools.newPool']()}</Button>
		{/if}
	{/snippet}
</PageHeader>

{#if userDeleteWarning}
	<Alert tone="warning" class="mb-4" data-testid="pool-user-delete-warning">
		<div class="flex items-start justify-between gap-3">
			<span>{userDeleteWarning}</span>
			<Button variant="ghost" size="sm" onclick={onDismissUserDeleteWarning}>{m['common.dismiss']()}</Button>
		</div>
	</Alert>
{/if}

{#if credentials}
	<PoolCredentialsBanner {credentials} onDismiss={onDismissCredentials} />
{/if}

{#if loading}
	<div role="status" aria-live="polite" class="sr-only">{m['common.loading']()}</div>
	<TableSkeleton columns={7} />
{:else if error}
	<Alert>{error}</Alert>
{:else}
	{#if saveError}
		<Alert class="mb-4">{saveError}</Alert>
	{/if}
	{#if deleteError}
		<Alert class="mb-4">{deleteError}</Alert>
	{/if}

	<TableCard>
		{#snippet toolbar()}
			<TextField
				type="search"
				class="w-full max-w-xs"
				placeholder={m['admin.pools.searchPlaceholder']()}
				aria-label={m['admin.pools.search']()}
				bind:value={search}
				oninput={updateSearch}
			>
				{#snippet leading()}
					<SearchIcon class="h-4 w-4" />
				{/snippet}
			</TextField>
			{#if hasFilters}
				<Button variant="secondary" size="sm" onclick={resetFilters}>{m['admin.pools.resetFilters']()}</Button>
			{/if}
			<span class="ml-auto text-sm text-muted-foreground">{resultCountText}</span>
		{/snippet}
		<table class="pv-table pv-responsive-table">
			<caption class="sr-only">{m['admin.pools.heading']()}</caption>
			<thead>
				<tr>
					<TableHeader text={m['admin.pools.accountColumn']()} column="name" activeColumn={sortBy} {sortDir} onSort={handleSort} />
					<th class="font-medium">{m['admin.pools.comment']()}</th>
					<TableHeader text={m['admin.pools.vmsColumn']()} tooltip={m['admin.pools.vmsTooltip']()} class="text-center" />
					<TableHeader text={m['common.total']()} column="total" activeColumn={sortBy} {sortDir} onSort={handleSort} class="text-center" />
					<TableHeader text={m['common.running']()} column="running" activeColumn={sortBy} {sortDir} onSort={handleSort} class="text-center" />
					<TableHeader text={m['common.stopped']()} column="stopped" activeColumn={sortBy} {sortDir} onSort={handleSort} class="text-center" />
					{#if !auditor}<th class="text-right font-medium">{m['common.actions']()}</th>{/if}
				</tr>
			</thead>
			<tbody>
				{#each pager.rows as pool (pool.name)}
					<tr class="group transition-colors hover:bg-muted/40">
						<td data-label={m['admin.pools.accountColumn']()}>
							<div class="min-w-0">
								<a
									href="{resolve('/admin/pools/[name]', { name: pool.name })}?cluster={encodeURIComponent(cluster)}"
									class="block break-words font-mono font-medium text-primary hover:underline"
								>{pool.linkedUser || `${pool.name}@pve`}</a>
								<span class="mt-1 block text-xs text-muted-foreground">
									{m['admin.pools.vmPoolName']({ name: pool.name })}
								</span>
							</div>
						</td>
						<td class="text-muted-foreground" data-label={m['admin.pools.comment']()}>
							{#if pool.comment}
								<span class="block max-w-xs truncate" title={pool.comment}>{pool.comment}</span>
							{:else}
								<span class="text-muted-foreground-subtle"> - </span>
							{/if}
						</td>
						<td class="text-center" data-label={m['admin.pools.vmsColumn']()}>
							<PoolVmBar running={pool.running} stopped={pool.stopped} total={pool.total} />
						</td>
						<td class="text-center font-mono tabular-nums" data-label={m['common.total']()}>{pool.total}</td>
						<td class="text-center font-mono tabular-nums" data-label={m['common.running']()}>{pool.running}</td>
						<td class="text-center font-mono tabular-nums" data-label={m['common.stopped']()}>{pool.stopped}</td>
						{#if !auditor}
							<td class="text-right" data-label={m['common.actions']()} data-nolabel="true">
								<Button
									variant="ghost"
									size="sm"
									label={m['admin.pools.deletePoolLabel']({ name: pool.name })}
									onclick={() => openDelete(pool.name)}
								>
									<TrashIcon class="h-4 w-4 text-destructive" />
								</Button>
							</td>
						{/if}
					</tr>
				{:else}
					<tr>
						<td colspan={auditor ? 6 : 7} class="p-0">
							{#if filteredPools.length === 0 && search === ''}
								<EmptyState title={emptyTitle()}>
									{#snippet actions()}
										{#if !auditor}<Button onclick={() => openCreate()}>{m['admin.pools.newPool']()}</Button>{/if}
									{/snippet}
								</EmptyState>
							{:else}
								<EmptyState title={emptyTitle()} />
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
		{#snippet footer()}
			<Pagination {pager} />
		{/snippet}
	</TableCard>
{/if}

{#key cluster}
<CreatePoolDialog
	{cluster}
	initialMode={createMode}
	bind:open={showCreate}
	saving={saving}
	error={saveError}
	onClose={closeCreate}
	onCreate={async (name, comment, link) => {
		try {
			await onCreate(name, comment, link);
			closeCreate();
		} catch {
			/* error shown via saveError */
		}
	}}
/>
{/key}
{#if deleteName}
	<DeletePoolConfirm
		open={true}
		poolName={deleteName}
		linked={!!pools.find((pool) => pool.name === deleteName)?.linkedUser}
		deleting={deleting === deleteName}
		error={deleteError}
		onClose={closeDelete}
		onConfirm={confirmDelete}
	/>
{/if}
