<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import {
		setAdminCatalogContext,
		type AdminTemplate,
		type AdminTemplatePatch
	} from '#lib/features/admin-catalog/admin-catalog.svelte.js';
	import CatalogListStates from '#lib/features/admin-catalog/CatalogListStates.svelte';
	import DeleteTemplateDialog from '#lib/features/admin-catalog/DeleteTemplateDialog.svelte';
	import CatalogToolbar from '#lib/features/admin-catalog/CatalogToolbar.svelte';
	import RemoveApprovalDialog from '#lib/features/admin-catalog/RemoveApprovalDialog.svelte';
	import TemplatesTable from '#lib/features/admin-catalog/TemplatesTable.svelte';
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import ClusterSelector from '#lib/shared/ui/ClusterSelector.svelte';
	import { saveAdminCluster } from '#lib/shared/clusters.js';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import Pagination from '#lib/shared/ui/Pagination.svelte';
	import { createPagination } from '#lib/shared/ui/list-pager.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';
	import { TEMPLATE_TABLE_COLUMNS } from '#lib/features/admin-catalog/template-view.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = setAdminCatalogContext();
	const session = getSessionContext();
	const toast = getToastContext();
	const pager = createPagination('templates', () => store.filteredTemplates);

	let editing = $state<AdminTemplate | null>(null);
	let removeTarget = $state<number | null>(null);
	let deleteTarget = $state<AdminTemplate | null>(null);

	// Operators may not read the nodes, which only hide templates of disabled ones.
	const load = () => store.loadTemplates({ withNodes: session?.role !== 'operator' });

	function confirmRemove(): void {
		const vmid = removeTarget;
		removeTarget = null;
		if (vmid !== null) void handleRemove(vmid);
	}

	let offVisible: (() => void) | undefined;

	onMount(() => {
		void load();
		offVisible = onVisibleRefresh(() => void store.refreshIfStale(() => load()));
	});
	onDestroy(() => offVisible?.());

	async function handleToggle(vmid: number, enabled: boolean): Promise<void> {
		try {
			await store.toggleTemplate(vmid, enabled);
			toast.success(
				enabled ? m['admin.templates.enabledSuccess']({ vmid }) : m['admin.templates.disabledSuccess']({ vmid })
			);
		} catch {
			toast.error(m['admin.catalog.toggleTemplateError']());
		}
	}

	async function handleRemove(vmid: number): Promise<void> {
		try {
			await store.removeTemplate(vmid);
			toast.success(m['admin.templates.removeSuccess']({ vmid }));
		} catch {
			toast.error(m['admin.templates.removeError']());
		}
	}

	async function handleEditSave(patch: AdminTemplatePatch): Promise<void> {
		if (editing === null) return;
		const vmid = editing.vmid;
		try {
			await store.updateTemplate(vmid, patch);
			editing = null;
			void load();
			toast.success(m['admin.templates.updateSuccess']({ vmid }));
		} catch {
			toast.error(m['admin.templates.updateError']());
		}
	}

	function handleClusterChange(value: string): void {
		saveAdminCluster(value);
		store.cluster = value;
		void load();
	}
</script>

<svelte:head>
	<title>{m['admin.templates.title']()}</title>
</svelte:head>

<PageHeader title={m['admin.templates.heading']()} eyebrow={m['chrome.adminNav.catalog']()} description={m['admin.templates.storageRule']()}>
	{#snippet actions()}
		<ClusterSelector
			options={store.clusterOptions}
			value={store.cluster}
			onChange={handleClusterChange}
			id="templates-cluster"
		/>
		{#if !session?.restricted}
			<ButtonLink href={resolve('/admin/cloud-images')} variant="secondary">{m['admin.cloudImages.createFromImage']()}</ButtonLink>
		{/if}
	{/snippet}
</PageHeader>

<CatalogListStates
	loading={store.loading}
	error={store.error}
	toggleError={store.toggleError}
	onRetry={() => void load()}
	columns={TEMPLATE_TABLE_COLUMNS}
	totalCount={store.templates.length}
	filteredCount={store.filteredTemplates.length}
	loadedLabel={m['admin.templates.templatesLoaded']({ count: store.filteredTemplates.length })}
	emptyTitle={m['admin.templates.emptyTitle']()}
	emptyDescription=""
	emptyActionLabel={session?.role === 'operator' ? '' : m['admin.templates.emptyAction']()}
	noMatchTitle={m['admin.templates.noMatchTitle']()}
	noMatchDescription={m['admin.templates.noMatchDescription']()}
	resetLabel={m['admin.templates.resetFilters']()}
	onResetFilters={() => store.resetTemplateFilters()}
>
	<TableCard>
		{#snippet toolbar()}
			<CatalogToolbar {store} kind="templates" />
		{/snippet}
		<TemplatesTable
			templates={pager.rows}
			toggling={store.toggling}
			onToggle={(vmid, e) => void handleToggle(vmid, e)}
			onRemove={(vmid) => (removeTarget = vmid)}
			onDelete={(template) => (deleteTarget = template)}
			onEdit={(template) => (editing = template)}
			editingVmid={editing?.vmid ?? null}
			saving={store.toggling?.startsWith('template:') ?? false}
			onSave={(patch) => void handleEditSave(patch)}
			onCancelEdit={() => (editing = null)}
			sortBy={store.templateSortBy}
			sortDir={store.templateSortDir}
			onSort={(column) => store.setTemplateSort(column)}
		/>
		{#snippet footer()}
			<Pagination {pager} />
		{/snippet}
	</TableCard>
</CatalogListStates>

<RemoveApprovalDialog
	open={removeTarget !== null}
	name={removeTarget === null ? '' : String(removeTarget)}
	onConfirm={confirmRemove}
	onClose={() => (removeTarget = null)}
/>

<DeleteTemplateDialog bind:template={deleteTarget} />
