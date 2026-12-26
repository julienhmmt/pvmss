<script lang="ts">
	import { formatGB } from '#lib/shared/format-bytes.js';
	import { getVmDetailContext, type VmDisk } from '../detail.svelte';
	import AddDiskDialog from './AddDiskDialog.svelte';
	import ResizeDiskDialog from './ResizeDiskDialog.svelte';
	import DeleteDiskDialog from './DeleteDiskDialog.svelte';
	import VmCdromCard from './VmCdromCard.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';

	const store = getVmDetailContext();

	let addOpen = $state(false);
	let resizeOpen = $state(false);
	let resizeTarget = $state<VmDisk | null>(null);
	let deleteOpen = $state(false);
	let deleteTarget = $state<VmDisk | null>(null);

	function openResize(disk: VmDisk): void {
		resizeTarget = disk;
		resizeOpen = true;
	}

	function openDelete(disk: VmDisk): void {
		deleteTarget = disk;
		deleteOpen = true;
	}

	let { readOnly = false }: { readOnly?: boolean } = $props();
</script>

<Card pad="lg" aria-labelledby="disks-heading">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div>
			<h2 id="disks-heading" class="text-lg font-semibold">{m['vms.disks.heading']()}</h2>
			<p class="mt-1 text-sm text-muted-foreground">
				{m['vms.disks.description']()}
			</p>
		</div>
		{#if !readOnly}
			<Button
				disabled={store.diskInFlight}
				onclick={() => (addOpen = true)}
				data-testid="vm-disk-add-open"
			>
				{m['vms.disks.addButton']()}
			</Button>
		{/if}
	</div>

	{#if store.hardwareLoading}
		<div class="mt-5" role="status">
			<span class="sr-only">{m['vms.disks.loading']()}</span>
			<TableSkeleton columns={4} />
		</div>
	{:else if store.hardwareError}
		<Alert class="mt-5">{store.hardwareError}</Alert>
	{:else if store.entity?.disks?.length}
		<div class="mt-5 overflow-x-auto">
			<table class="pv-table pv-responsive-table">
				<thead>
					<tr class="border-b border-border text-xs text-muted-foreground">
						<th class="font-medium">{m['vms.disks.tableDisk']()}</th>
						<th class="font-medium">{m['vms.disks.tableStorage']()}</th>
						<th class="font-medium">{m['vms.disks.tableSize']()}</th>
						{#if !readOnly}
							<th class="font-medium">{m['common.actions']()}</th>
						{/if}
					</tr>
				</thead>
				<tbody>
					{#each store.entity.disks as disk (disk.key)}
						<tr class="border-b border-border last:border-b-0">
							<td class="font-medium" data-label={m['vms.disks.tableDisk']()}>
								<span class="font-mono">{disk.key}</span>
								{#if disk.isBoot}
									<Pill tone="off" dot={false} class="ml-2" label={m['common.boot']()} />
								{/if}
							</td>
							<td class="font-mono text-muted-foreground" data-label={m['vms.disks.tableStorage']()}>
								{disk.storage}
							</td>
							<td class="font-mono" data-label={m['vms.disks.tableSize']()}>{formatGB(disk.sizeGB)}</td>
							{#if !readOnly}
								<td data-label={m['common.actions']()}>
									<div class="flex flex-wrap items-center gap-2">
										<Button
											variant="secondary"
											size="sm"
											disabled={store.diskInFlight}
											onclick={() => openResize(disk)}
											data-testid={`vm-disk-resize-open-${disk.key}`}
										>
											{m['vms.disks.resize']()}
										</Button>
										<Button
											variant="destructive"
											size="sm"
											disabled={store.diskInFlight || disk.isBoot}
											onclick={() => openDelete(disk)}
											data-testid={`vm-disk-delete-open-${disk.key}`}
										>
											{disk.isBoot ? m['common.protected']() : m['common.delete']()}
										</Button>
									</div>
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else}
		<EmptyState
			title={m['vms.disks.empty']()}
			class="mt-5 rounded-xl border border-dashed border-border"
		>
			{#snippet actions()}
				{#if !readOnly}
					<Button onclick={() => (addOpen = true)}>{m['vms.disks.addButton']()}</Button>
				{/if}
			{/snippet}
		</EmptyState>
	{/if}
	{#if store.diskError}
		<Alert class="mt-3">{store.diskError}</Alert>
	{/if}
</Card>

<section class="mt-4" aria-label={m['vms.disks.cdromSection']()}>
	<VmCdromCard {readOnly} />
</section>

<AddDiskDialog bind:open={addOpen} />
<ResizeDiskDialog bind:open={resizeOpen} disk={resizeTarget} />
<DeleteDiskDialog bind:open={deleteOpen} disk={deleteTarget} />
