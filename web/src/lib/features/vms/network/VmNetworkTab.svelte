<script lang="ts">
	import { getVmDetailContext, type VmNetworkInterface } from '../detail.svelte';
	import EditNetworkInterfaceDialog from './EditNetworkInterfaceDialog.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import CopyChip from '#lib/shared/ui/CopyChip.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';

	const store = getVmDetailContext();
	const network = $derived(store.entity?.privateNetwork);
	let confirming = $state(false);

	let editOpen = $state(false);
	let editTarget = $state<VmNetworkInterface | null>(null);

	function openEdit(iface: VmNetworkInterface): void {
		editTarget = iface;
		editOpen = true;
	}

	const guestAgentHint = $derived.by((): string | null => {
		switch (store.entity?.guestAgent) {
			case 'disabled':
				return m['vms.network.agentDisabled']();
			case 'unreachable':
				return m['vms.network.agentUnreachable']();
			case 'ok':
				return store.entity?.networkInterfaces?.some((nic) => nic.ipAddresses.length > 0)
					? null
					: m['vms.network.noIps']();
			default:
				return null;
		}
	});

	let { readOnly = false }: { readOnly?: boolean } = $props();
</script>

<Card pad="lg" aria-labelledby="network-heading">
	<h2 id="network-heading" class="text-lg font-semibold">{m['vms.network.heading']()}</h2>
	<p class="mt-1 text-sm text-muted-foreground">{m['vms.network.description']()}</p>

	{#if store.hardwareLoading}
		<div class="mt-5" role="status">
			<span class="sr-only">{m['vms.network.loading']()}</span>
			<TableSkeleton columns={8} />
		</div>
	{:else if store.hardwareError}
		<Alert class="mt-5">{store.hardwareError}</Alert>
	{:else if store.entity?.networkInterfaces?.length}
		<div class="mt-5 overflow-x-auto">
			<table class="pv-table pv-responsive-table">
				<thead>
					<tr class="border-b border-border text-xs text-muted-foreground">
						<th class="font-medium">{m['vms.network.columnInterface']()}</th>
						<th class="font-medium">{m['vms.network.columnBridge']()}</th>
						<th class="font-medium">{m['vms.network.columnModel']()}</th>
						<th class="font-medium">{m['vms.network.columnMac']()}</th>
						<th class="font-medium">{m['vms.network.columnVlan']()}</th>
						<th class="font-medium">{m['vms.network.columnRate']()}</th>
						<th class="font-medium">{m['vms.network.columnIps']()}</th>
						{#if !readOnly}
							<th class="font-medium">{m['common.actions']()}</th>
						{/if}
					</tr>
				</thead>
				<tbody>
					{#each store.entity.networkInterfaces as nic (nic.index)}
						<tr class="border-b border-border last:border-b-0" data-testid={`vm-nic-${nic.index}`}>
							<td class="font-medium font-mono" data-label={m['vms.network.columnInterface']()}>
								net{nic.index}
							</td>
							<td class="font-mono text-muted-foreground" data-label={m['vms.network.columnBridge']()}>
								{nic.bridge}
							</td>
							<td class="font-mono text-muted-foreground" data-label={m['vms.network.columnModel']()}>
								{nic.model}
							</td>
							<td data-label={m['vms.network.columnMac']()}>
								<CopyChip value={nic.mac} testId={`vm-nic-mac-copy-${nic.index}`} />
							</td>
							<td class="font-mono text-muted-foreground" data-label={m['vms.network.columnVlan']()}>
								{nic.vlan ?? m['common.dash']()}
							</td>
							<td class="font-mono text-muted-foreground" data-label={m['vms.network.columnRate']()}>
								{nic.rateMbps ? m['vms.network.rateValue']({ rate: nic.rateMbps }) : m['common.dash']()}
							</td>
							<td data-label={m['vms.network.columnIps']()}>
								{#if nic.ipAddresses.length}
									<div class="flex flex-wrap gap-1">
										{#each nic.ipAddresses as ip (ip)}
											<CopyChip value={ip} />
										{/each}
									</div>
								{:else}
									<span class="text-muted-foreground">{m['common.dash']()}</span>
								{/if}
							</td>
							{#if !readOnly}
								<td data-label={m['common.actions']()}>
									{#if network?.bridge === nic.bridge}
										{network.name}
									{:else}
									<Button
										variant="secondary"
										size="sm"
										disabled={store.networkInFlight}
										onclick={() => openEdit(nic)}
										data-testid={`vm-nic-edit-open-${nic.index}`}
									>
										{m['common.edit']()}
									</Button>
									{/if}
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if guestAgentHint}
			<p class="mt-3 text-xs text-muted-foreground" role="note">{guestAgentHint}</p>
		{/if}
	{:else}
		<EmptyState
			title={m['vms.network.empty']()}
			class="mt-5 rounded-xl border border-dashed border-border"
		/>
	{/if}
	{#if network}
		<section class="mt-5 grid gap-2 border-t border-border pt-4">
			<h3 class="font-medium">{network.name} · <code>{network.subnet}</code></h3>
			<p class="text-sm text-muted-foreground">{m['privateNetworks.info']()}</p>
			{#if network.address}
				<div><CopyChip value={network.address} /></div>
				<p class="text-sm text-muted-foreground">{m['privateNetworks.manual']()}</p>
			{/if}
			{#if !readOnly && !network.readOnly}
				<div><Button variant="secondary" loading={store.networkInFlight}
					onclick={() => network?.bridge ? (confirming = true) : void store.setPrivateNetwork(true)}>
					{network.bridge ? m['privateNetworks.detach']() : m['privateNetworks.attach']()}
				</Button></div>
			{/if}
		</section>
		<ConfirmDialog open={confirming} title={m['privateNetworks.detach']()} message={m['privateNetworks.detachHint']()}
			confirmLabel={m['privateNetworks.detach']()} cancelLabel={m['common.cancel']()}
			onConfirm={() => { confirming = false; void store.setPrivateNetwork(false); }} onClose={() => (confirming = false)} />
	{/if}
	{#if store.writeError}
		<Alert class="mt-3">{store.writeError}</Alert>
	{/if}
</Card>

<EditNetworkInterfaceDialog bind:open={editOpen} iface={editTarget} />
