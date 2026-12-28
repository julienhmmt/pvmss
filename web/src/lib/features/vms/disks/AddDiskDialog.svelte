<script lang="ts">
	import { getVmDetailContext } from '../detail.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { diskSizeCeiling } from './disk-limit';
	import { storageSnapshotHint } from '../storage-snapshots';

	const store = getVmDetailContext();

	interface Props {
		open?: boolean;
	}

	let { open = $bindable(false) }: Props = $props();

	let bus = $state<'virtio' | 'scsi' | 'sata' | 'ide'>('scsi');
	let storage = $state('');
	let sizeGB = $state('10');

	const maxDiskGB = $derived(diskSizeCeiling(store.hardwareOptions?.limits.maxDiskPerVMGB, store.entity?.disks));

	// The VM's total disk count against the admin cap (0 = uncapped): the boot
	// disk counts, so the dialog closes the form when the cap is already met.
	const atDiskCap = $derived.by(() => {
		const cap = store.hardwareOptions?.limits.maxDisksPerVM;
		if (cap === undefined || cap === 0) return false;
		return (store.entity?.disks?.length ?? 0) >= cap;
	});

	const sizeNum = $derived(Number(sizeGB));
	const sizeError = $derived(
		Number.isInteger(sizeNum) && sizeNum >= 1 && sizeNum <= maxDiskGB
			? null
			: m['vms.create.diskOutOfRange']({ min: 1, max: maxDiskGB })
	);

	const busOptions = $derived.by(() => {
		const slots = store.hardwareOptions?.limits.remainingBusSlots;
		return (
			[
				{ value: 'scsi', label: 'SCSI' },
				{ value: 'virtio', label: 'VirtIO' },
				{ value: 'sata', label: 'SATA' },
				{ value: 'ide', label: 'IDE' }
			] as const
		).map((option) => ({
			value: option.value,
			label: option.label,
			disabled: slots !== undefined && slots[option.value] !== undefined && slots[option.value]! <= 0
		}));
	});

	function close(): void {
		open = false;
	}

	async function submit(): Promise<void> {
		if (!storage || sizeError !== null || atDiskCap) return;
		if (await store.addDisk(bus, storage, sizeNum)) close();
	}

	// Only the VM's own node's storages: the request carries the storage name
	// and the server resolves it against that node, and offering every node's
	// storages repeats names (a storage can exist on several nodes), which
	// Select keys by value - a duplicate key throws and the dialog never renders.
	const storageOptions = $derived(
		(store.hardwareOptions?.storages ?? [])
			.filter((option) => option.node === store.entity?.node)
			.map((option) => ({ value: option.storage, label: option.storage }))
	);
	const snapshotHint = $derived(
		storageSnapshotHint(
			store.hardwareOptions?.storages.find((option) => option.node === store.entity?.node && option.storage === storage)?.snapshots
		)
	);
</script>

<Dialog bind:open labelledBy="add-disk-title" onClose={close}>
	<h2 id="add-disk-title" class="mb-4 text-lg font-semibold">{m['vms.disks.addDialogTitle']()}</h2>
	{#if atDiskCap}
		<p class="mb-3 text-sm text-muted-foreground" data-testid="add-disk-at-cap">
			{m['vms.disks.addAtCap']({ max: String(store.hardwareOptions?.limits.maxDisksPerVM ?? 0) })}
		</p>
	{/if}
	<form
		class="grid gap-3"
		onsubmit={(event) => {
			event.preventDefault();
			void submit();
		}}
	>
		<FormField label={m['vms.disks.addBus']()} required>
			{#snippet children({ id, describedBy, invalid })}
				<Select
					{id}
					{describedBy}
					{invalid}
					value={bus}
					onchange={(e: Event & { currentTarget: HTMLSelectElement }) => (bus = e.currentTarget.value as typeof bus)}
					options={busOptions}
					required
				/>
			{/snippet}
		</FormField>
		<FormField label={m['vms.disks.addStorage']()} hint={snapshotHint} required error={store.diskError}>
			{#snippet children({ id, describedBy, invalid })}
				<Select
					{id}
					{describedBy}
					{invalid}
					bind:value={storage}
					placeholder={m['vms.disks.addSelectStorage']()}
					options={storageOptions}
					required
					data-testid="add-disk-storage"
				/>
			{/snippet}
		</FormField>
		<FormField
			label={m['vms.disks.addSize']()}
			hint={m['vms.create.diskLimitHint']({ min: 1, max: maxDiskGB })}
			error={sizeError}
			required
		>
			{#snippet children({ id, describedBy, invalid })}
				<TextField
					{id}
					{describedBy}
					{invalid}
					type="number"
					min={1}
					max={maxDiskGB}
					value={sizeGB}
					oninput={(e: Event & { currentTarget: HTMLInputElement }) => (sizeGB = e.currentTarget.value)}
					required
					data-testid="add-disk-size"
				/>
			{/snippet}
		</FormField>
		<div class="mt-2 flex justify-end gap-2">
			<Button type="button" variant="ghost" onclick={close}>{m['common.cancel']()}</Button>
			<Button
				type="submit"
				loading={store.diskInFlight}
				disabled={atDiskCap}
				data-testid="add-disk-submit"
			>
				{store.diskInFlight ? m['common.adding']() : m['vms.disks.addButton']()}
			</Button>
		</div>
	</form>
</Dialog>
