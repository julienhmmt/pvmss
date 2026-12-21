<script lang="ts">
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import ClusterFormDialog from './ClusterFormDialog.svelte';
	import { statusHint, statusLabel, statusTone, type AdminCluster, type AdminClustersStore, type ClusterInput } from './clusters.svelte';
	import { resolve } from '$app/paths';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Menu from '#lib/shared/ui/Menu.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import Switch from '#lib/shared/ui/Switch.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import Pagination from '#lib/shared/ui/Pagination.svelte';
	import { createPagination } from '#lib/shared/ui/list-pager.svelte.js';
	const pager = createPagination('clusters', () => store.clusters);
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';
	import { m } from '#lib/paraglide/messages.js';

	const session = getSessionContext();
	const auditor = $derived(session?.role === 'auditor');


	interface Props {
		store: AdminClustersStore;
	}

	let { store }: Props = $props();
	let formOpen = $state(false);
	let editing = $state<AdminCluster | null>(null);
	let pendingDelete = $state<AdminCluster | null>(null);

	function openForm(cluster: AdminCluster | null): void {
		editing = cluster;
		formOpen = true;
	}

	async function confirmRemove(): Promise<void> {
		const cluster = pendingDelete;
		if (cluster === null) return;
		await store.remove(cluster.name);
		pendingDelete = null;
	}

	async function renameCluster(newName: string): Promise<boolean> {
		const target = editing;
		if (target === null) return false;
		const succeeded = await store.rename(target.name, newName);
		// The edited row no longer exists under the old id - close the form.
		if (succeeded) {
			formOpen = false;
		}
		return succeeded;
	}

	async function saveCluster(input: ClusterInput): Promise<void> {
		const succeeded =
			editing === null
				? await store.create(input)
				: await store.update(editing.name, {
						displayName: input.displayName ?? '',
						requireTotp: input.requireTotp,
						oidcRealm: input.oidcRealm ?? '',
						url: input.url,
						tlsInsecureSkipVerify: input.tlsInsecureSkipVerify,
						tokenId: input.tokenId,
						tokenSecret: input.tokenSecret,
						tls: input.tls
					});
		// Failure leaves the dialog open with store.error rendered inline
		// (ClusterFormDialog's error prop) - closing unconditionally here hid
		// create/update failures behind an easy-to-miss page-top banner.
		if (succeeded) {
			formOpen = false;
		}
	}
</script>

<PageHeader title={m['admin.clusters.heading']()} eyebrow={m['chrome.adminNav.infrastructure']()} description={m['admin.clusters.description']()}>
	{#snippet actions()}
		{#if !auditor}<Button data-shortcut="new" onclick={() => void openForm(null)}>{m['admin.clusters.addCluster']()}</Button>{/if}
	{/snippet}
</PageHeader>

<section class="w-full">
	{#if store.announce}<p class="sr-only" role="status" aria-live="polite">{store.announce}</p>{/if}
	{#if store.error}<Alert class="mb-4">{store.error}</Alert>{/if}
	{#if store.loading}
		<div role="status" aria-live="polite" class="sr-only">{m['admin.clusters.loading']()}</div>
		<TableSkeleton columns={6} />
	{:else if store.clusters.length === 0}
		<EmptyState title={m['admin.clusters.empty']()}>
			{#snippet actions()}
				{#if !auditor}<Button onclick={() => void openForm(null)}>{m['admin.clusters.addCluster']()}</Button>{/if}
			{/snippet}
		</EmptyState>
	{:else}
		<TableCard>
			<table class="pv-table pv-responsive-table">
				<caption class="sr-only">{m['admin.clusters.caption']()}</caption>
				<thead>
					<tr>
						<th scope="col" class="font-medium">{m['common.name']()}</th>
						<th scope="col" class="font-medium">{m['common.status']()}</th>
						<th scope="col" class="font-medium">{m['admin.clusters.version']()}</th>
						<th scope="col" class="font-medium">{m['admin.clusters.nodesVms']()}</th>
						<th scope="col" class="font-medium">{m['admin.clusters.vmCreation']()}</th>
						{#if !auditor}<th scope="col" class="font-medium">{m['common.actions']()}</th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each pager.rows as cluster (cluster.name)}
						<tr class="relative align-top">
							<td data-label={m['common.name']()}>
								<a class="font-medium hover:underline after:absolute after:inset-0 after:content-['']" href={resolve('/admin/clusters/[name]', { name: cluster.name })}>{cluster.displayName || cluster.name}</a>
								<div class="text-xs text-muted-foreground">{cluster.name}</div>
								<div class="max-w-xs truncate text-xs text-muted-foreground" title={cluster.url}>{cluster.url}</div>
							</td>
							<td data-label={m['common.status']()}>
								<Pill tone={statusTone(cluster.lastTestStatus)} label={statusLabel(cluster.lastTestStatus)} />
								{#if cluster.lastTestMessage}
									<div class="mt-1 text-xs text-muted-foreground">{cluster.lastTestMessage}</div>
								{:else if statusHint(cluster.lastTestStatus)}
									<div class="mt-1 text-xs text-muted-foreground">{statusHint(cluster.lastTestStatus)}</div>
								{/if}
							</td>
							<td class="text-muted-foreground" data-label={m['admin.clusters.version']()}>{cluster.proxmoxVersion ?? ' - '}</td>
							<td data-label={m['admin.clusters.nodesVms']()}>{cluster.nodeCount} / {cluster.vmCount}</td>

							<td class="relative z-10" data-label={m['admin.clusters.vmCreation']()}>
								<Switch label={m['admin.clusters.vmCreationLabel']({ name: cluster.displayName || cluster.name })} checked={cluster.vmCreationEnabled} disabled={auditor || store.rowBusy(cluster.name)} onToggle={() => void store.setVMCreation(cluster.name, !cluster.vmCreationEnabled)} />
							</td>
							{#if !auditor}
								<td class="relative z-10" data-label={m['common.actions']()}>
									<div class="flex flex-wrap gap-2">
										<Button variant="secondary" size="sm" disabled={store.rowBusy(cluster.name)} label={m['admin.clusters.testLabel']({ name: cluster.name })} onclick={() => void store.test(cluster.name)}>{m['admin.clusters.test']()}</Button>
										<Menu
											label={m['admin.clusters.moreLabel']({ name: cluster.name })}
											size="sm"
											testId="cluster-more-{cluster.name}"
											items={[
												{ label: m['common.edit'](), disabled: store.rowBusy(cluster.name), onclick: () => void openForm(cluster), testId: `cluster-edit-${cluster.name}` },
												{ label: m['admin.clusters.remove'](), destructive: true, disabled: store.rowBusy(cluster.name), onclick: () => (pendingDelete = cluster), testId: `cluster-remove-${cluster.name}` }
											]}
										/>
									</div>
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
			{#snippet footer()}
				<Pagination {pager} />
			{/snippet}
		</TableCard>
	{/if}
</section>

<ConfirmDialog
	open={pendingDelete !== null}
	title={m['admin.clusters.removeTitle']({ name: pendingDelete?.name ?? '' })}
	message={m['admin.clusters.removeConfirm']()}
	confirmLabel={m['admin.clusters.remove']()}
	cancelLabel={m['common.cancel']()}
	confirming={store.isBusy(`remove:${pendingDelete?.name}`)}
	confirmText={pendingDelete?.name ?? ''}
	testId="cluster-remove-confirm"
	onConfirm={() => void confirmRemove()}
	onClose={() => (pendingDelete = null)}
/>

<ClusterFormDialog
	bind:open={formOpen}
	{editing}
	saving={store.isBusy('create') || store.isBusy(`update:${editing?.name}`)}
	error={store.error}
	onClose={() => (formOpen = false)}
	onSubmit={saveCluster}
	onRename={renameCluster}
/>
