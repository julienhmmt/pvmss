<script lang="ts">
	/**
	 * Address ranges, one per network. A new machine created from a cloud-init
	 * template on that network gets a free address from it.
	 */
	import { fetchIpRanges, removeIpRange, saveIpRange, type IpRange } from './ip-ranges';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		cluster: string;
		/** Bridge names of the cluster; repeated names are offered once. */
		bridges: readonly string[];
	}

	let { cluster, bridges }: Props = $props();

	const session = getSessionContext();
	const toast = getToastContext();
	const auditor = $derived(session?.role === 'auditor');
	const bridgeNames = $derived([...new Set(bridges)].sort());

	let ranges = $state.raw<IpRange[]>([]);
	let loadFailed = $state(false);

	let open = $state(false);
	let editing = $state(false);
	let saving = $state(false);
	let saveError = $state<string | null>(null);
	let bridge = $state('');
	let vlan = $state<string | number>(0);
	let firstIp = $state('');
	let lastIp = $state('');
	let prefix = $state<string | number>(24);
	let gateway = $state('');
	let dns = $state('');

	let removeTarget = $state.raw<IpRange | null>(null);

	async function load(target: string): Promise<void> {
		try {
			const rows = await fetchIpRanges(target);
			if (target !== cluster) return;
			ranges = rows;
			loadFailed = false;
		} catch {
			if (target === cluster) loadFailed = true;
		}
	}

	$effect(() => {
		if (cluster === '') return;
		ranges = [];
		void load(cluster);
	});

	function networkName(range: Pick<IpRange, 'bridge' | 'vlan'>): string {
		return range.vlan === 0 ? range.bridge : m['admin.ipRanges.networkVlan']({ bridge: range.bridge, vlan: range.vlan });
	}

	function edit(range: IpRange | null): void {
		editing = range !== null;
		bridge = range?.bridge ?? bridgeNames[0] ?? '';
		vlan = range?.vlan ?? 0;
		firstIp = range?.firstIp ?? '';
		lastIp = range?.lastIp ?? '';
		prefix = range?.prefix ?? 24;
		gateway = range?.gateway ?? '';
		dns = range?.dns ?? '';
		saveError = null;
		open = true;
	}

	async function save(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (saving) return;
		// Saving replaces the network's range, so adding must not overwrite one.
		if (!editing && ranges.some((range) => range.bridge === bridge && range.vlan === Number(vlan))) {
			saveError = m['admin.ipRanges.errorExists']();
			return;
		}
		saving = true;
		saveError = null;
		try {
			await saveIpRange(cluster, { bridge, vlan: Number(vlan), firstIp, lastIp, prefix: Number(prefix), gateway, dns });
			open = false;
			toast.success(m['admin.ipRanges.saved']());
			await load(cluster);
		} catch (err) {
			saveError = err instanceof ApiRequestError ? err.message : m['admin.ipRanges.errorSave']();
		} finally {
			saving = false;
		}
	}

	async function confirmRemove(): Promise<void> {
		const target = removeTarget;
		removeTarget = null;
		if (!target) return;
		try {
			await removeIpRange(cluster, target.bridge, target.vlan);
			toast.success(m['admin.ipRanges.removed']());
			await load(cluster);
		} catch {
			toast.error(m['admin.ipRanges.errorRemove']());
		}
	}
</script>

<section class="mt-8" aria-labelledby="ip-ranges-title" data-testid="ip-ranges">
	<div class="mb-4 flex flex-wrap items-end justify-between gap-4">
		<div class="max-w-2xl">
			<h2 id="ip-ranges-title" class="text-lg font-semibold">{m['admin.ipRanges.title']()}</h2>
			<p class="mt-1 text-sm text-muted-foreground">{m['admin.ipRanges.description']()}</p>
		</div>
		{#if !auditor}
			<Button variant="secondary" onclick={() => edit(null)} disabled={bridgeNames.length === 0} data-testid="ip-range-add">
				{m['admin.ipRanges.add']()}
			</Button>
		{/if}
	</div>

	{#if loadFailed}
		<Alert tone="error" role="alert">{m['admin.ipRanges.errorLoad']()}</Alert>
	{:else if ranges.length === 0}
		<p class="text-sm text-muted-foreground">{m['admin.ipRanges.empty']()}</p>
	{:else}
		<TableCard>
			<table class="pv-table pv-responsive-table">
				<caption class="sr-only">{m['admin.ipRanges.title']()}</caption>
				<thead>
					<tr>
						<th scope="col">{m['admin.ipRanges.network']()}</th>
						<th scope="col">{m['admin.ipRanges.range']()}</th>
						<th scope="col">{m['admin.ipRanges.gateway']()}</th>
						<th scope="col">{m['admin.ipRanges.used']()}</th>
						{#if !auditor}<th scope="col">{m['common.actions']()}</th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each ranges as range (`${range.bridge}/${range.vlan}`)}
						<tr data-testid="ip-range-row">
							<td class="font-mono font-medium" data-label={m['admin.ipRanges.network']()}>{networkName(range)}</td>
							<td class="font-mono" data-label={m['admin.ipRanges.range']()}>{range.firstIp} - {range.lastIp} /{range.prefix}</td>
							<td class="font-mono" data-label={m['admin.ipRanges.gateway']()}>{range.gateway || m['common.dash']()}</td>
							<td class="tabular-nums" data-label={m['admin.ipRanges.used']()}>{range.used} / {range.total}</td>
							{#if !auditor}
								<td data-label={m['common.actions']()}>
									<div class="flex gap-2">
										<Button
											variant="ghost"
											size="sm"
											onclick={() => edit(range)}
											aria-label={m['admin.ipRanges.editLabel']({ network: networkName(range) })}
										>
											{m['common.edit']()}
										</Button>
										<Button
											variant="ghost"
											size="sm"
											onclick={() => (removeTarget = range)}
											aria-label={m['admin.ipRanges.removeLabel']({ network: networkName(range) })}
										>
											{m['common.delete']()}
										</Button>
									</div>
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</TableCard>
	{/if}
</section>

<Dialog bind:open labelledBy="ip-range-dialog-title" onClose={() => (open = false)} size="lg">
	<h2 id="ip-range-dialog-title" class="mb-4 text-lg font-semibold">
		{editing ? m['admin.ipRanges.edit']() : m['admin.ipRanges.add']()}
	</h2>
	<form class="grid gap-4" onsubmit={save}>
		<Alert tone="info" role="status">{m['admin.ipRanges.outside']()}</Alert>
		<div class="grid gap-4 sm:grid-cols-2 sm:items-end">
			<FormField label={m['admin.ipRanges.bridge']()} required>
				{#snippet children({ id, describedBy })}
					<Select {id} {describedBy} bind:value={bridge} options={editing ? [bridge] : bridgeNames} disabled={editing} required />
				{/snippet}
			</FormField>
			<FormField label="VLAN" hint={m['admin.ipRanges.vlanHint']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} type="number" min={0} max={4094} bind:value={vlan} disabled={editing} required />
				{/snippet}
			</FormField>
			<FormField label={m['admin.ipRanges.firstIp']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={firstIp} placeholder="192.168.1.100" autocomplete="off" required />
				{/snippet}
			</FormField>
			<FormField label={m['admin.ipRanges.lastIp']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={lastIp} placeholder="192.168.1.150" autocomplete="off" required />
				{/snippet}
			</FormField>
			<FormField label={m['admin.ipRanges.prefix']()} hint={m['admin.ipRanges.prefixHint']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} type="number" min={16} max={30} bind:value={prefix} required />
				{/snippet}
			</FormField>
			<FormField label={m['admin.ipRanges.gateway']()} optional>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={gateway} placeholder="192.168.1.1" autocomplete="off" />
				{/snippet}
			</FormField>
		</div>
		<FormField label={m['admin.ipRanges.dns']()} hint={m['admin.ipRanges.dnsHint']()} optional>
			{#snippet children({ id, describedBy })}
				<TextField {id} {describedBy} bind:value={dns} autocomplete="off" />
			{/snippet}
		</FormField>
		{#if saveError}
			<Alert tone="error" role="alert">{saveError}</Alert>
		{/if}
		<div class="flex justify-end gap-2">
			<Button type="button" variant="ghost" onclick={() => (open = false)}>{m['common.cancel']()}</Button>
			<Button type="submit" loading={saving} data-testid="ip-range-save">{m['common.save']()}</Button>
		</div>
	</form>
</Dialog>

<ConfirmDialog
	open={removeTarget !== null}
	title={m['admin.ipRanges.removeTitle']()}
	message={m['admin.ipRanges.removeBody']({ network: removeTarget ? networkName(removeTarget) : '' })}
	confirmLabel={m['common.delete']()}
	cancelLabel={m['common.cancel']()}
	testId="ip-range-remove-confirm"
	onConfirm={() => void confirmRemove()}
	onClose={() => (removeTarget = null)}
/>
