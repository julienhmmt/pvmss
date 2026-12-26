<script lang="ts">
	/**
	 * Builds a template from a cloud image: one already on a Proxmox storage, or
	 * one the node downloads first. Users still pick their own size when they
	 * create a machine; the hardware here is what they start from.
	 */
	import {
		startTemplateBuild,
		suggestTemplateName,
		type CloudImageOptions,
		type NodeResource
	} from './template-builds';
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import { formatBytes } from '#lib/shared/format-bytes.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import FormSection from '#lib/shared/ui/FormSection.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	const DOWNLOAD = 'download';

	interface Props {
		cluster: string;
		options: CloudImageOptions;
		/** Index in `options.images` of the image to start with; -1 to download one. */
		initial: number;
		cancelHref: string;
		onStarted: (name: string) => void;
	}

	let { cluster, options, initial, cancelHref, onStarted }: Props = $props();

	/** Index of an image in `options.images`, or DOWNLOAD. */
	// svelte-ignore state_referenced_locally
	let source = $state(initial >= 0 ? String(initial) : DOWNLOAD);
	/** Index of a storage in `options.importStorages`. */
	let target = $state('0');
	let url = $state('');
	let checksum = $state('');
	let diskStorage = $state('');
	let bridge = $state('');
	let cpuCores = $state<string | number>(2);
	let memoryMB = $state<string | number>(2048);
	let diskGB = $state<string | number>(10);
	let uefi = $state(true);
	let starting = $state(false);
	let startError = $state<string | null>(null);

	const image = $derived(source === DOWNLOAD ? undefined : options.images[Number(source)]);
	const importStorage = $derived(options.importStorages[Number(target)]);
	const node = $derived(source === DOWNLOAD ? importStorage?.node : image?.node);
	const diskStorages = $derived(namesOn(options.diskStorages, node));
	const bridges = $derived(namesOn(options.bridges, node));
	const unapproved = $derived(node !== undefined && (diskStorages.length === 0 || bridges.length === 0));

	// Follows the image until the administrator types a name.
	let name = $derived(suggestTemplateName(source === DOWNLOAD ? url : (image?.file ?? '')));

	function namesOn(resources: NodeResource[], wanted: string | undefined): string[] {
		return resources.filter((resource) => resource.node === wanted).map((resource) => resource.name);
	}

	// Another node has other storages and bridges.
	$effect(() => {
		if (!diskStorages.includes(diskStorage)) diskStorage = diskStorages[0] ?? '';
		if (!bridges.includes(bridge)) bridge = bridges[0] ?? '';
	});

	async function start(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (starting || node === undefined) return;
		starting = true;
		startError = null;
		try {
			const build = await startTemplateBuild(cluster, {
				node,
				name,
				imageStorage: image?.storage ?? importStorage?.name ?? '',
				file: image?.file ?? '',
				url: image ? '' : url.trim(),
				checksum: image ? '' : checksum.trim(),
				diskStorage,
				bridge,
				cpuCores: Number(cpuCores),
				memoryMB: Number(memoryMB),
				diskGB: Number(diskGB),
				uefi
			});
			onStarted(build.name);
		} catch (err) {
			startError = err instanceof ApiRequestError ? err.message : m['admin.cloudImages.errorStart']();
		} finally {
			starting = false;
		}
	}
</script>

<Card>
	<form class="grid gap-8" onsubmit={start} data-testid="cloud-image-form">
		<FormSection legend={m['admin.cloudImages.image']()}>
			<FormField label={m['admin.cloudImages.source']()} required>
				{#snippet children({ id, describedBy })}
					<Select
						{id}
						{describedBy}
						bind:value={source}
						options={[
							...options.images.map((item, index) => ({
								value: String(index),
								label: `${item.file} (${formatBytes(item.sizeBytes)}, ${item.node} / ${item.storage})`
							})),
							{ value: DOWNLOAD, label: m['admin.cloudImages.download']() }
						]}
						required
					/>
				{/snippet}
			</FormField>
			{#if source === DOWNLOAD}
				<FormField label={m['admin.cloudImages.url']()} hint={m['admin.cloudImages.urlHint']()} required>
					{#snippet children({ id, describedBy })}
						<TextField
							{id}
							{describedBy}
							type="url"
							bind:value={url}
							placeholder="https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2"
							autocomplete="off"
							required
						/>
					{/snippet}
				</FormField>
				<div class="grid gap-4 sm:grid-cols-2">
					<FormField label={m['admin.cloudImages.target']()} hint={m['admin.cloudImages.targetHint']()} required>
						{#snippet children({ id, describedBy })}
							<Select
								{id}
								{describedBy}
								bind:value={target}
								options={options.importStorages.map((item, index) => ({ value: String(index), label: `${item.node} / ${item.name}` }))}
								required
							/>
						{/snippet}
					</FormField>
					<FormField label={m['admin.cloudImages.checksum']()} hint={m['admin.cloudImages.checksumHint']()} optional>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} bind:value={checksum} autocomplete="off" />
						{/snippet}
					</FormField>
				</div>
			{/if}
		</FormSection>

		<FormSection legend={m['admin.cloudImages.template']()}>
			<FormField label={m['admin.cloudImages.name']()} hint={m['admin.cloudImages.nameHint']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={name} maxLength={63} autocomplete="off" required />
				{/snippet}
			</FormField>
			{#if unapproved}
				<Alert tone="warning" role="status">{m['admin.cloudImages.unapproved']({ node: node ?? '' })}</Alert>
			{:else}
				<div class="grid gap-4 sm:grid-cols-2">
					<FormField label={m['admin.cloudImages.diskStorage']()} required>
						{#snippet children({ id, describedBy })}
							<Select {id} {describedBy} bind:value={diskStorage} options={diskStorages} required />
						{/snippet}
					</FormField>
					<FormField label={m['admin.cloudImages.bridge']()} required>
						{#snippet children({ id, describedBy })}
							<Select {id} {describedBy} bind:value={bridge} options={bridges} required />
						{/snippet}
					</FormField>
				</div>
			{/if}
		</FormSection>

		<FormSection legend={m['admin.cloudImages.hardware']()} description={m['admin.cloudImages.hardwareHint']()}>
			<div class="grid gap-4 sm:grid-cols-3">
				<FormField label={m['admin.profiles.vcpuCores']()} required>
					{#snippet children({ id, describedBy })}
						<TextField {id} {describedBy} type="number" min={1} max={32} bind:value={cpuCores} required />
					{/snippet}
				</FormField>
				<FormField label={m['admin.profiles.memoryMb']()} required>
					{#snippet children({ id, describedBy })}
						<TextField {id} {describedBy} type="number" min={128} max={65536} step={128} bind:value={memoryMB} required />
					{/snippet}
				</FormField>
				<FormField label={m['admin.profiles.diskGb']()} required>
					{#snippet children({ id, describedBy })}
						<TextField {id} {describedBy} type="number" min={1} max={2048} bind:value={diskGB} required />
					{/snippet}
				</FormField>
			</div>
			<Checkbox label={m['admin.cloudImages.uefi']()} hint={m['admin.cloudImages.uefiHint']()} bind:checked={uefi} />
		</FormSection>

		{#if startError}
			<Alert tone="error" role="alert">{startError}</Alert>
		{/if}
		<div class="flex flex-wrap justify-end gap-2 border-t border-border pt-5">
			<ButtonLink href={cancelHref} variant="ghost">{m['common.cancel']()}</ButtonLink>
			<Button type="submit" loading={starting} disabled={unapproved} data-testid="cloud-image-start">{m['admin.cloudImages.start']()}</Button>
		</div>
	</form>
</Card>
