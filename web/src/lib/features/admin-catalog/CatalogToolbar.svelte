<script lang="ts">
	/**
	 * Filter row shared by the admin catalog tables. The kind config carries
	 * store accessors and message keys; the markup is written once.
	 */
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { AdminCatalogStore } from './admin-catalog.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Menu from '#lib/shared/ui/Menu.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { bulkTargets, runBulk } from './catalog-bulk.js';
	import { m } from '#lib/paraglide/messages.js';

	const session = getSessionContext();
	const readOnly = $derived(session?.restricted ?? false);


	type CatalogKind = 'nodes' | 'bridges' | 'storages' | 'isos' | 'templates';

	type Store = AdminCatalogStore;
	type SelectOption = { value: string; label: string };

	interface SelectSpec {
		/** Options from the store, or a static translated list. */
		options: (store: Store) => readonly (string | SelectOption)[];
		get: (store: Store) => string;
		set: (store: Store, value: string) => void;
		/** Accessible name; the first option only shows the current value. */
		label: () => string;
		/** Disabled first option - "all" style prompt. Omit for a labelled list. */
		placeholder?: () => string;
		testid: string;
		class?: string;
	}

	interface KindConfig {
		search: {
			get: (store: Store) => string;
			set: (store: Store, value: string) => void;
			placeholder: () => string;
			testid: string;
		};
		selects: SelectSpec[];
		/** True when a filter or sort differs from the default - gates the reset button. */
		active: (store: Store) => boolean;
		reset: (store: Store) => void;
		resetLabel: () => string;
		resetTestId: string;
		count: (store: Store) => number;
		countLabel: (count: number) => string;
		countTestId: string;
	}

	type EnabledFilter = 'all' | 'enabled' | 'disabled';
	type ActiveFilter = 'all' | 'active' | 'inactive';

	/** The enabled/disabled select every catalog shares; only the labels differ. */
	function enabledSelect(
		get: (store: Store) => EnabledFilter,
		set: (store: Store, value: EnabledFilter) => void,
		labels: [() => string, () => string, () => string],
		testid: string
	): SelectSpec {
		return {
			options: () => [
				{ value: 'all', label: labels[0]() },
				{ value: 'enabled', label: labels[1]() },
				{ value: 'disabled', label: labels[2]() }
			],
			get,
			set: (store, value) => set(store, value as EnabledFilter),
			label: () => m['admin.catalog.statusColumn'](),
			testid
		};
	}

	const CONFIG: Record<CatalogKind, KindConfig> = {
		nodes: {
			search: {
				get: (s) => s.nodeSearch,
				set: (s, v) => (s.nodeSearch = v),
				placeholder: () => m['admin.nodes.searchPlaceholder'](),
				testid: 'node-search'
			},
			selects: [
				{
					options: (s) => s.nodeStatusFilterOptions,
					get: (s) => s.nodeStatusFilter,
					set: (s, v) => (s.nodeStatusFilter = v),
					placeholder: () => m['admin.nodes.filterAllStatuses'](),
					label: () => m['common.status'](),
					testid: 'node-status-filter',
					class: 'w-full sm:w-48'
				},
				enabledSelect(
					(s) => s.nodeEnabledFilter,
					(s, v) => (s.nodeEnabledFilter = v),
					[
						() => m['admin.nodes.filterAllEnabled'](),
						() => m['admin.nodes.filterEnabled'](),
						() => m['admin.nodes.filterDisabled']()
					],
					'node-enabled-filter'
				)
			],
			active: (s) =>
				s.nodeSearch !== '' ||
				s.nodeStatusFilter !== '' ||
				s.nodeEnabledFilter !== 'all' ||
				s.nodeSortBy !== 'name' ||
				s.nodeSortDir !== 'asc',
			reset: (s) => s.resetNodeFilters(),
			resetLabel: () => m['admin.nodes.resetFilters'](),
			resetTestId: 'node-reset-filters',
			count: (s) => s.filteredNodes.length,
			countLabel: (n) => m['admin.nodes.resultCount']({ count: n }),
			countTestId: 'node-result-count'
		},
		bridges: {
			search: {
				get: (s) => s.bridgeSearch,
				set: (s, v) => (s.bridgeSearch = v),
				placeholder: () => m['admin.bridges.searchPlaceholder'](),
				testid: 'bridge-search'
			},
			selects: [
				{
					options: (s) => s.bridgeNodeOptions,
					get: (s) => s.bridgeNodeFilter,
					set: (s, v) => (s.bridgeNodeFilter = v),
					placeholder: () => m['admin.bridges.filterAllNodes'](),
					label: () => m['common.node'](),
					testid: 'bridge-node-filter'
				},
				{
					options: () => [
						{ value: 'all', label: m['admin.bridges.filterActive']() },
						{ value: 'active', label: m['admin.bridges.filterActiveOnly']() },
						{ value: 'inactive', label: m['admin.bridges.filterInactiveOnly']() }
					],
					get: (s) => s.bridgeActiveFilter,
					set: (s, v) => (s.bridgeActiveFilter = v as ActiveFilter),
					label: () => m['common.active'](),
					testid: 'bridge-active-filter'
				},
				enabledSelect(
					(s) => s.bridgeEnabledFilter,
					(s, v) => (s.bridgeEnabledFilter = v),
					[
						() => m['admin.bridges.filterAllEnabled'](),
						() => m['common.enabled'](),
						() => m['common.disabled']()
					],
					'bridge-enabled-filter'
				)
			],
			active: (s) =>
				s.bridgeSearch !== '' ||
				s.bridgeNodeFilter !== '' ||
				s.bridgeActiveFilter !== 'all' ||
				s.bridgeEnabledFilter !== 'all' ||
				s.bridgeSortBy !== 'name' ||
				s.bridgeSortDir !== 'asc',
			reset: (s) => s.resetBridgeFilters(),
			resetLabel: () => m['admin.bridges.resetFilters'](),
			resetTestId: 'bridge-reset-filters',
			count: (s) => s.filteredBridges.length,
			countLabel: (n) => m['admin.bridges.resultCount']({ count: n }),
			countTestId: 'bridge-result-count'
		},
		storages: {
			search: {
				get: (s) => s.storageSearch,
				set: (s, v) => (s.storageSearch = v),
				placeholder: () => m['admin.storages.searchPlaceholder'](),
				testid: 'storage-search'
			},
			selects: [
				{
					options: (s) => s.storageNodeOptions,
					get: (s) => s.storageNodeFilter,
					set: (s, v) => (s.storageNodeFilter = v),
					placeholder: () => m['admin.storages.filterAllNodes'](),
					label: () => m['common.node'](),
					testid: 'storage-node-filter'
				},
				{
					options: (s) => s.storageTypeOptions,
					get: (s) => s.storageTypeFilter,
					set: (s, v) => (s.storageTypeFilter = v),
					placeholder: () => m['admin.storages.filterAllTypes'](),
					label: () => m['common.type'](),
					testid: 'storage-type-filter'
				},
				enabledSelect(
					(s) => s.storageEnabledFilter,
					(s, v) => (s.storageEnabledFilter = v),
					[
						() => m['admin.storages.filterAllEnabled'](),
						() => m['common.enabled'](),
						() => m['common.disabled']()
					],
					'storage-enabled-filter'
				)
			],
			active: (s) =>
				s.storageSearch !== '' ||
				s.storageNodeFilter !== '' ||
				s.storageTypeFilter !== '' ||
				s.storageEnabledFilter !== 'all' ||
				s.storageSortBy !== 'name' ||
				s.storageSortDir !== 'asc',
			reset: (s) => s.resetStorageFilters(),
			resetLabel: () => m['admin.storages.resetFilters'](),
			resetTestId: 'storage-reset-filters',
			count: (s) => s.filteredStorageCount,
			countLabel: (n) => m['admin.storages.resultCount']({ count: n }),
			countTestId: 'storage-result-count'
		},
		isos: {
			search: {
				get: (s) => s.isoSearch,
				set: (s, v) => (s.isoSearch = v),
				placeholder: () => m['admin.isos.searchPlaceholder'](),
				testid: 'iso-search'
			},
			selects: [
				{
					options: (s) => s.isoStorageOptions,
					get: (s) => s.isoStorageFilter,
					set: (s, v) => (s.isoStorageFilter = v),
					placeholder: () => m['admin.isos.filterStorage'](),
					label: () => m['common.storage'](),
					testid: 'iso-storage-filter'
				},
				{
					options: (s) => s.isoNodeOptions,
					get: (s) => s.isoNodeFilter,
					set: (s, v) => (s.isoNodeFilter = v),
					placeholder: () => m['admin.isos.filterNode'](),
					label: () => m['common.node'](),
					testid: 'iso-node-filter'
				},
				enabledSelect(
					(s) => s.isoEnabledFilter,
					(s, v) => (s.isoEnabledFilter = v),
					[
						() => m['admin.isos.filterEnabled'](),
						() => m['admin.isos.filterEnabledOnly'](),
						() => m['admin.isos.filterDisabledOnly']()
					],
					'iso-enabled-filter'
				)
			],
			active: (s) =>
				s.isoSearch !== '' ||
				s.isoStorageFilter !== '' ||
				s.isoNodeFilter !== '' ||
				s.isoEnabledFilter !== 'all' ||
				s.isoSortBy !== 'file' ||
				s.isoSortDir !== 'asc',
			reset: (s) => s.resetISOFilters(),
			resetLabel: () => m['admin.isos.resetFilters'](),
			resetTestId: 'iso-reset-filters',
			count: (s) => s.filteredIsos.length,
			countLabel: (n) => m['admin.isos.resultCount']({ count: n }),
			countTestId: 'iso-result-count'
		},
		templates: {
			search: {
				get: (s) => s.templateSearch,
				set: (s, v) => (s.templateSearch = v),
				placeholder: () => m['admin.templates.searchPlaceholder'](),
				testid: 'template-search'
			},
			selects: [
				{
					options: (s) => s.templateStorageOptions,
					get: (s) => s.templateStorageFilter,
					set: (s, v) => (s.templateStorageFilter = v),
					placeholder: () => m['admin.templates.filterStorage'](),
					label: () => m['common.storage'](),
					testid: 'template-storage-filter'
				},
				{
					options: (s) => s.templateNodeOptions,
					get: (s) => s.templateNodeFilter,
					set: (s, v) => (s.templateNodeFilter = v),
					placeholder: () => m['admin.templates.filterNode'](),
					label: () => m['common.node'](),
					testid: 'template-node-filter'
				},
				enabledSelect(
					(s) => s.templateEnabledFilter,
					(s, v) => (s.templateEnabledFilter = v),
					[
						() => m['admin.templates.filterEnabled'](),
						() => m['admin.templates.filterEnabledOnly'](),
						() => m['admin.templates.filterDisabledOnly']()
					],
					'template-enabled-filter'
				),
				{
					options: () => [
						{ value: 'all', label: m['admin.templates.filterHealthAll']() },
						{ value: 'warning', label: m['admin.templates.filterWarningOnly']() },
						{ value: 'clean', label: m['admin.templates.filterCleanOnly']() }
					],
					get: (s) => s.templateWarningFilter,
					set: (s, v) => (s.templateWarningFilter = v as 'all' | 'warning' | 'clean'),
					label: () => m['admin.templates.healthLabel'](),
					testid: 'template-warning-filter'
				}
			],
			active: (s) =>
				s.templateSearch !== '' ||
				s.templateStorageFilter !== '' ||
				s.templateNodeFilter !== '' ||
				s.templateEnabledFilter !== 'all' ||
				s.templateWarningFilter !== 'all' ||
				s.templateSortBy !== 'vmid' ||
				s.templateSortDir !== 'asc',
			reset: (s) => s.resetTemplateFilters(),
			resetLabel: () => m['admin.templates.resetFilters'](),
			resetTestId: 'template-reset-filters',
			count: (s) => s.filteredTemplates.length,
			countLabel: (n) => m['admin.templates.resultCount']({ count: n }),
			countTestId: 'template-result-count'
		}
	};

	interface Props {
		store: Store;
		kind: CatalogKind;
	}

	let { store, kind }: Props = $props();
	const config = $derived(CONFIG[kind]);

	const toast = getToastContext();
	// Bulk enable/disable over the filtered rows; null = no confirm open.
	let bulkEnable = $state<boolean | null>(null);
	let bulkRunning = $state(false);
	const toEnable = $derived(bulkTargets(store, kind, true));
	const toDisable = $derived(bulkTargets(store, kind, false));
	const pendingTargets = $derived(bulkEnable === null ? [] : bulkEnable ? toEnable : toDisable);
	const vmNodes = $derived(pendingTargets.filter((t) => t.vmCount > 0).length);

	async function confirmBulk(): Promise<void> {
		if (bulkEnable === null) return;
		bulkRunning = true;
		const result = await runBulk(pendingTargets, bulkEnable);
		bulkRunning = false;
		bulkEnable = null;
		if (result.failed === 0) toast.success(m['admin.catalog.bulk.done']({ count: result.done }));
		else toast.error(m['admin.catalog.bulk.partial']({ done: result.done, failed: result.failed }));
	}
</script>

<div class="flex min-w-0 flex-1 basis-64 flex-wrap items-center gap-3">
<TextField
	type="search"
	class="w-full sm:w-64"
	placeholder={config.search.placeholder()}
	aria-label={config.search.placeholder()}
	value={config.search.get(store)}
	oninput={(event: Event) => config.search.set(store, (event.currentTarget as HTMLInputElement).value)}
	data-testid={config.search.testid}
/>
{#each config.selects as select (select.testid)}
	<Select
		class={select.class ?? 'w-full sm:w-44'}
		aria-label={select.label()}
		placeholder={select.placeholder?.()}
		options={select.options(store)}
		value={select.get(store)}
		onchange={(event: Event) => select.set(store, (event.currentTarget as HTMLSelectElement).value)}
		data-testid={select.testid}
	/>
{/each}
{#if config.active(store)}
	<Button
		variant="secondary"
		size="sm"
		onclick={() => config.reset(store)}
		data-testid={config.resetTestId}
	>
		{config.resetLabel()}
	</Button>
{/if}
</div>
<div class="ml-auto flex shrink-0 items-center gap-3">
<span class="whitespace-nowrap text-xs text-muted-foreground" data-testid={config.countTestId}>
	{config.countLabel(config.count(store))}
</span>
{#if !readOnly}
	<Menu
		label={m['admin.catalog.bulk.menu']()}
		size="sm"
		testId="catalog-bulk-menu"
		items={[
			{
				label: m['admin.catalog.bulk.approveAll']({ count: toEnable.length }),
				disabled: toEnable.length === 0 || bulkRunning,
				onclick: () => (bulkEnable = true),
				testId: 'catalog-bulk-enable'
			},
			{
				label: m['admin.catalog.bulk.revokeAll']({ count: toDisable.length }),
				destructive: true,
				disabled: toDisable.length === 0 || bulkRunning,
				onclick: () => (bulkEnable = false),
				testId: 'catalog-bulk-disable'
			}
		]}
	/>
{/if}
</div>

<ConfirmDialog
	open={bulkEnable !== null}
	title={bulkEnable ? m['admin.catalog.bulk.approveTitle']() : m['admin.catalog.bulk.revokeTitle']()}
	message={vmNodes > 0
		? `${m['admin.catalog.bulk.body']()} ${m['admin.catalog.bulk.vmWarning']({ count: vmNodes })}`
		: m['admin.catalog.bulk.body']()}
	confirmLabel={bulkEnable ? m['admin.catalog.bulk.confirmApprove']() : m['admin.catalog.bulk.confirmRevoke']()}
	cancelLabel={m['common.cancel']()}
	tone={bulkEnable ? 'primary' : 'destructive'}
	confirming={bulkRunning}
	testId="catalog-bulk-confirm"
	onConfirm={() => void confirmBulk()}
	onClose={() => {
		if (!bulkRunning) bulkEnable = null;
	}}
/>
