<script lang="ts">
	/**
	 * Builds a template from a cloud image: one already on a Proxmox storage, or
	 * one the node downloads first. Users still pick their own size when they
	 * create a machine; the hardware here is what they start from.
	 */
	import {
		canHostTemplate,
		startTemplateBuild,
		storageLocation,
		suggestTemplateName,
		type CloudImage,
		type CloudImageOptions,
		type ImportStorage
	} from './template-builds';
	import { resolve } from '$app/paths';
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
		/** Image to start with; none to download one. */
		initial: CloudImage | undefined;
		/** A build is running on the cluster: only one at a time. */
		busy: boolean;
		cancelHref: string;
		onStarted: (name: string) => void;
	}

	let { cluster, options, initial, busy, cancelHref, onStarted }: Props = $props();

	// Keys, not positions: the lists change when a build ends while the form is open.
	/** Key of an image, or DOWNLOAD. */
	// svelte-ignore state_referenced_locally
	let source = $state(initial ? imageKey(initial) : DOWNLOAD);
	// svelte-ignore state_referenced_locally
	let target = $state(storageKey(options.importStorages.find((storage) => storage.nodes.some(hostable)) ?? options.importStorages[0]));
	let chosenNode = $state('');
	let chosenStorage = $state('');
	let chosenBridge = $state('');
	let url = $state('');
	let checksum = $state('');
	let cpuCores = $state<string | number>(2);
	let memoryMB = $state<string | number>(2048);
	let diskGB = $state<string | number>(10);
	let uefi = $state(true);
	let starting = $state(false);
	let startError = $state<string | null>(null);

	const image = $derived(source === DOWNLOAD ? undefined : options.images.find((item) => imageKey(item) === source));
	const importStorage = $derived(options.importStorages.find((item) => storageKey(item) === target));
	/** Nodes that see the image: the template goes on one of them. */
	const nodes = $derived((source === DOWNLOAD ? importStorage?.nodes : image?.nodes) ?? []);
	// A choice holds as long as it is still offered.
	const node = $derived(nodes.includes(chosenNode) ? chosenNode : (nodes.find(hostable) ?? nodes[0] ?? ''));
	const host = $derived(options.nodes.find((item) => item.name === node));
	const unapproved = $derived(!canHostTemplate(host));
	const diskStorage = $derived(host?.diskStorages.includes(chosenStorage) ? chosenStorage : (host?.diskStorages[0] ?? ''));
	const bridge = $derived(host?.bridges.some((item) => item.name === chosenBridge) ? chosenBridge : (host?.bridges[0]?.name ?? ''));

	// Follows the image until the administrator types a name.
	const suggestedName = $derived(suggestTemplateName(source === DOWNLOAD ? url : (image?.file ?? '')));
	let name = $derived(suggestedName);

	function imageKey(item: CloudImage): string {
		return JSON.stringify([item.storage, item.shared ? '' : item.nodes[0], item.file]);
	}

	function storageKey(item: ImportStorage | undefined): string {
		return item ? JSON.stringify([item.name, item.shared ? '' : item.nodes[0]]) : '';
	}

	function hostable(name: string): boolean {
		return canHostTemplate(options.nodes.find((item) => item.name === name));
	}

	async function start(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (starting || busy || unapproved) return;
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
							...options.images.map((item) => ({
								value: imageKey(item),
								label: `${item.file} - ${formatBytes(item.sizeBytes)} - ${storageLocation(item.storage, item.nodes)}`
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
					<FormField label={m['admin.cloudImages.target']()} required>
						{#snippet children({ id, describedBy })}
							<Select
								{id}
								{describedBy}
								bind:value={target}
								options={options.importStorages.map((item) => ({ value: storageKey(item), label: storageLocation(item.name, item.nodes) }))}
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
			{#if options.nodes.length > 1}
				<FormField label={m['admin.cloudImages.node']()} hint={m['admin.cloudImages.nodeHint']()} required>
					{#snippet children({ id, describedBy })}
						<Select {id} {describedBy} bind:value={() => node, (value) => (chosenNode = value)} options={nodes} required />
					{/snippet}
				</FormField>
			{/if}
			{#if unapproved}
				<Alert tone="warning" role="status">
					<p>{m['admin.cloudImages.unapproved']({ node })}</p>
					<p class="mt-1 flex flex-wrap gap-x-4">
						<a class="underline underline-offset-2" href={resolve('/admin/nodes')}>{m['chrome.adminNav.nodes']()}</a>
						<a class="underline underline-offset-2" href={resolve('/admin/storages')}>{m['chrome.adminNav.storages']()}</a>
						<a class="underline underline-offset-2" href={resolve('/admin/bridges')}>{m['chrome.adminNav.bridges']()}</a>
					</p>
				</Alert>
			{:else}
				<div class="grid gap-4 sm:grid-cols-2">
					<FormField label={m['admin.cloudImages.diskStorage']()} required>
						{#snippet children({ id, describedBy })}
							<Select {id} {describedBy} bind:value={() => diskStorage, (value) => (chosenStorage = value)} options={host?.diskStorages ?? []} required />
						{/snippet}
					</FormField>
					<FormField label={m['admin.cloudImages.bridge']()} required>
						{#snippet children({ id, describedBy })}
							<Select
								{id}
								{describedBy}
								bind:value={() => bridge, (value) => (chosenBridge = value)}
								options={(host?.bridges ?? []).map((item) => ({ value: item.name, label: item.comment ? `${item.name} - ${item.comment}` : item.name }))}
								required
							/>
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
			<Button type="submit" loading={starting} disabled={unapproved || busy} data-testid="cloud-image-start">{m['admin.cloudImages.start']()}</Button>
		</div>
	</form>
</Card>
