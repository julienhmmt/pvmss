<script lang="ts">
	import { formatGB } from '#lib/shared/format-bytes.js';
	import { getVmCreateContext, gabaritCeiling, DISK_BUSES } from '../create.svelte';
	import { storageSnapshotHint } from '#lib/features/vms/storage-snapshots.js';
	import { m } from '#lib/paraglide/messages.js';
	import Button from '#lib/shared/ui/Button.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';

	interface Props {
		showErrors?: boolean;
	}

	let { showErrors = false }: Props = $props();

	// Disk step: the boot disk plus extra rows. A Windows ISO pins every bus
	// to SATA; a bus with no free slot (the catalog's busSlots minus the rows
	// on it) is disabled. A template clone keeps its boot bus read-only because
	// Proxmox clone cannot move the inherited disk to another bus.
	const form = getVmCreateContext();
	let storageTouched = $state(false);

	const isISO = $derived(form.sourceType === 'iso');
	const isTemplate = $derived(form.sourceType === 'template');
	const windowsPin = $derived(isISO && form.isWindowsInstall());

	const storagesOnNode = $derived(
		(form.catalog?.storages ?? []).filter((storage) => storage.node === form.node)
	);
	const storageError = $derived(
		form.node !== '' && storagesOnNode.length === 0
			? m['vms.create.noStorageOnNode']({ node: form.node })
			: (showErrors || storageTouched) && form.diskStorage === ''
				? m['vms.create.errorStorageRequired']()
				: null
	);

	const maxDiskGB = $derived(gabaritCeiling(form.catalog?.gabarit?.maxDiskPerVMGB, 2048));
	// The effective floor: the template's disk for clones (issue 04).
	const minDiskGB = $derived(Math.max(1, form.templateMinDiskGB));
	const diskError = $derived(
		Number.isInteger(form.diskSizeGB) && form.diskSizeGB >= 1 && form.diskSizeGB <= maxDiskGB
			? null
			: m['vms.create.diskOutOfRange']({ min: 1, max: maxDiskGB })
	);

	// Issue 04: mirror buildCloneSpec (vm/create.go) so the user sees when a
	// full copy - minutes and real space - is coming instead of a linked
	// clone. A target storage differing from the template's disk storage
	// forces a full copy.
	const selectedTemplate = $derived(isTemplate ? form.selectedTemplate() : undefined);
	const templateBootBus = $derived(selectedTemplate?.diskBus || 'scsi');
	const fullCloneHint = $derived(
		selectedTemplate !== undefined && form.diskStorage !== '' && form.diskStorage !== selectedTemplate.diskStorage
			? m['vms.create.fullCloneHintStorage']()
			: null
	);

	const storageOptions = $derived(
		storagesOnNode.map((storage) => ({
			value: storage.name,
			label: m['vms.create.optionWithLocation']({ name: storage.name, node: storage.node, cluster: form.clusterDisplayName() })
		}))
	);

	function snapshotHint(name: string): string | undefined {
		return storageSnapshotHint(storagesOnNode.find((storage) => storage.name === name)?.snapshots);
	}

	// rowIndex -1 is the boot disk, otherwise the index in form.extraDisks.
	function busOptions(rowIndex: number): { value: string; label: string; disabled: boolean }[] {
		return DISK_BUSES.map((bus) => ({ value: bus, label: bus, disabled: form.slotsRemaining(bus, rowIndex) <= 0 }));
	}

	function extraSizeError(sizeGB: number): string | null {
		return Number.isInteger(sizeGB) && sizeGB >= 1 ? null : m['vms.create.diskOutOfRange']({ min: 1, max: maxDiskGB });
	}
</script>

<div class="grid gap-4">
	{#if form.node !== '' && form.catalog}
		<p class="text-sm text-muted-foreground">
			{m['vms.create.selectedContext']({ node: form.node, cluster: form.clusterDisplayName() })}
		</p>
	{/if}

	{#if isISO}
		<FormField label={m['vms.create.diskBus']()} hint={windowsPin ? m['vms.create.diskBusWindowsHint']() : undefined}>
			{#snippet children({ id, describedBy, invalid })}
				{#if windowsPin}
					<Select {id} {describedBy} {invalid} value="sata" disabled options={['sata']} />
				{:else}
					<Select {id} {describedBy} {invalid} bind:value={form.diskBus} options={busOptions(-1)} />
				{/if}
			{/snippet}
		</FormField>
	{/if}

	{#if selectedTemplate !== undefined}
		<section class="grid gap-3 rounded-lg border border-border bg-muted/40 p-4" data-testid="template-boot-disk" aria-label={m['vms.create.bootDisk']()}>
			<div>
				<h3 class="text-sm font-medium text-foreground">{m['vms.create.bootDisk']()}</h3>
				<p class="mt-1 text-xs text-muted-foreground">{m['vms.create.diskBusTemplateHint']()}</p>
			</div>
			<dl class="grid gap-3 text-sm sm:grid-cols-4">
				<div>
					<dt class="text-xs text-muted-foreground">{m['vms.create.diskBus']()}</dt>
					<dd class="mt-0.5 font-medium text-foreground" data-testid="template-boot-bus">{templateBootBus}</dd>
				</div>
				<div>
					<dt class="text-xs text-muted-foreground">{m['vms.create.storage']()}</dt>
					<dd class="mt-0.5 font-medium text-foreground">{selectedTemplate.diskStorage}</dd>
				</div>
				<div>
					<dt class="text-xs text-muted-foreground">{m['vms.create.templateMinimumSize']()}</dt>
					<dd class="mt-0.5 font-medium text-foreground">{formatGB(selectedTemplate.diskSizeGB)}</dd>
				</div>
				<div>
					<dt class="text-xs text-muted-foreground">{m['vms.create.fieldLabel.diskCount']()}</dt>
					<dd class="mt-0.5 font-medium text-foreground">{selectedTemplate.diskCount}</dd>
				</div>
			</dl>
		</section>
	{/if}

	<FormField label={m['vms.create.storage']()} hint={snapshotHint(form.diskStorage)} required error={storageError}>
		{#snippet children({ id, describedBy, invalid })}
			<Select
				{id}
				{describedBy}
				{invalid}
				bind:value={form.diskStorage}
				onblur={() => (storageTouched = true)}
				placeholder={m['vms.create.chooseStorage']()}
				options={storageOptions}
			/>
		{/snippet}
	</FormField>

	<FormField label={m['vms.create.size']()} hint={m['vms.create.diskLimitHint']({ min: minDiskGB, max: maxDiskGB })} required error={diskError}>
		{#snippet children({ id, describedBy, invalid })}
			<TextField {id} {describedBy} {invalid} type="number" min={minDiskGB} max={maxDiskGB} bind:value={form.diskSizeGB} required />
		{/snippet}
	</FormField>

	{#if fullCloneHint !== null}
		<p class="text-sm text-muted-foreground" data-testid="full-clone-hint">{fullCloneHint}</p>
	{/if}

	{#each form.extraDisks as extra, index (index)}
		<div class="grid gap-4 rounded-lg border border-border p-4" data-testid="extra-disk-row">
			<div class="flex items-center justify-between">
				<span class="text-sm font-medium text-foreground">{m['vms.create.diskLabel']({ index: form.inheritedDiskCount() + index + 1 })}</span>
				<Button variant="outline" size="sm" class="text-destructive" onclick={() => form.removeDisk(index)}>
					<svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
						<path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6" />
					</svg>
					{m['vms.create.removeNic']()}
				</Button>
			</div>

			<FormField label={m['vms.create.diskBus']()}>
				{#snippet children({ id, describedBy, invalid })}
					{#if windowsPin}
						<Select {id} {describedBy} {invalid} value="sata" disabled options={['sata']} />
					{:else}
						<Select {id} {describedBy} {invalid} bind:value={extra.bus} options={busOptions(index)} />
					{/if}
				{/snippet}
			</FormField>

			<FormField
				label={m['vms.create.storage']()}
				hint={snapshotHint(extra.storage)}
				required
				error={showErrors && extra.storage === '' ? m['vms.create.errorStorageRequired']() : null}
			>
				{#snippet children({ id, describedBy, invalid })}
					<Select {id} {describedBy} {invalid} bind:value={extra.storage} placeholder={m['vms.create.chooseStorage']()} options={storageOptions} />
				{/snippet}
			</FormField>

			<FormField label={m['vms.create.size']()} required error={showErrors ? extraSizeError(extra.sizeGB) : null}>
				{#snippet children({ id, describedBy, invalid })}
					<TextField {id} {describedBy} {invalid} type="number" min={1} max={maxDiskGB} bind:value={extra.sizeGB} required />
				{/snippet}
			</FormField>
		</div>
	{/each}

	{#if form.extraDisks.length > 0}
		<p class="text-sm text-muted-foreground" data-testid="disk-total">
			{m['vms.create.diskTotal']({ count: form.totalDiskCount(), used: form.totalDiskGB(), max: maxDiskGB })}
		</p>
	{/if}

	{#if form.canAddDisk()}
		<Button variant="secondary" size="sm" class="justify-self-start" onclick={() => form.addDisk()}>
			<svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
				<line x1="12" y1="5" x2="12" y2="19" />
				<line x1="5" y1="12" x2="19" y2="12" />
			</svg>
			{m['vms.create.addDisk']()}
		</Button>
	{/if}
</div>
