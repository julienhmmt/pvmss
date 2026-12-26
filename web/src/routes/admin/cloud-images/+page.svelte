<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { CloudImagesStore } from '#lib/features/admin-catalog/cloud-images.svelte.js';
	import CloudImagesToolbar from '#lib/features/admin-catalog/CloudImagesToolbar.svelte';
	import CloudImagesTable from '#lib/features/admin-catalog/CloudImagesTable.svelte';
	import TemplateBuildsTable from '#lib/features/admin-catalog/TemplateBuildsTable.svelte';
	import type { CloudImage } from '#lib/features/admin-catalog/template-builds.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import ClusterSelector from '#lib/shared/ui/ClusterSelector.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Pagination from '#lib/shared/ui/Pagination.svelte';
	import { createPagination } from '#lib/shared/ui/list-pager.svelte.js';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';
	import { m } from '#lib/paraglide/messages.js';

	const store = new CloudImagesStore();
	const pager = createPagination('cloud-images', () => store.filtered);
	const session = getSessionContext();
	const auditor = $derived(session?.role === 'auditor');
	const formPath = resolve('/admin/cloud-images/new');
	const noStorage = $derived(store.options !== null && store.options.importStorages.length === 0);

	onMount(() => void store.load());

	$effect(() => store.follow());

	function formHref(image: CloudImage): string {
		return `${formPath}?${new URLSearchParams({ node: image.nodes[0] ?? '', storage: image.storage, file: image.file }).toString()}`;
	}
</script>

<svelte:head>
	<title>{m['admin.cloudImages.title']()}</title>
</svelte:head>

{#snippet downloadLink()}
	<ButtonLink href={formPath} data-testid="cloud-image-download">{m['admin.cloudImages.downloadAction']()}</ButtonLink>
{/snippet}

<PageHeader title={m['admin.cloudImages.heading']()} eyebrow={m['chrome.adminNav.catalog']()} description={m['admin.cloudImages.description']()}>
	{#snippet actions()}
		<ClusterSelector options={store.clusterOptions} value={store.cluster} onChange={(value) => store.setCluster(value)} id="cloud-images-cluster" />
		{#if !auditor && store.options && store.options.images.length > 0}{@render downloadLink()}{/if}
	{/snippet}
</PageHeader>

{#if store.error}
	<Alert>{store.error}</Alert>
	<Button variant="secondary" size="sm" class="mt-3" onclick={() => void store.load()}>{m['common.retry']()}</Button>
{:else if store.options === null}
	<div role="status" class="sr-only">{m['common.loading']()}</div>
	<TableSkeleton columns={5} />
{:else}
	{#if store.offlineNodes.length > 0}
		<Alert tone="info" role="status" class="mb-4">{m['admin.cloudImages.offline']({ nodes: store.offlineNodes.join(', ') })}</Alert>
	{/if}
	{#if noStorage}
		<Alert tone="warning" role="status">{m['admin.cloudImages.noStorage']()}</Alert>
	{:else if store.options.images.length === 0}
		<TableCard>
			<EmptyState title={m['admin.cloudImages.emptyTitle']()} description={m['admin.cloudImages.emptyDescription']()}>
				{#snippet actions()}
					{#if !auditor}{@render downloadLink()}{/if}
				{/snippet}
			</EmptyState>
		</TableCard>
	{:else}
		<TableCard>
			{#snippet toolbar()}
				<CloudImagesToolbar {store} />
			{/snippet}
			<CloudImagesTable
				images={pager.rows}
				{formHref}
				readonly={auditor}
				sortBy={store.sortBy}
				sortDir={store.sortDir}
				onSort={(column) => store.sort(column)}
			/>
			{#snippet footer()}
				<Pagination {pager} />
			{/snippet}
		</TableCard>
	{/if}

	{#if store.builds.length > 0}
		<section class="mt-8" aria-labelledby="cloud-image-builds-title">
			<div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
				<h2 id="cloud-image-builds-title" class="text-lg font-semibold">{m['admin.cloudImages.builds']()}</h2>
				<ButtonLink href={resolve('/admin/templates')} variant="link">{m['admin.cloudImages.seeTemplates']()}</ButtonLink>
			</div>
			<TableCard>
				<TemplateBuildsTable builds={store.builds} />
			</TableCard>
		</section>
	{/if}
{/if}
