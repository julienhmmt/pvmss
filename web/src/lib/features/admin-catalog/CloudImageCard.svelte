<script lang="ts">
	/**
	 * Builds a template from a cloud image: one already on a Proxmox storage, or
	 * one the node downloads first. The server does the work, so the page can be
	 * closed while it runs.
	 */
	import {
		fetchCloudImageOptions,
		fetchTemplateBuilds,
		isRunning,
		startTemplateBuild,
		suggestTemplateName,
		type BuildStep,
		type CloudImageOptions,
		type NodeResource,
		type TemplateBuild
	} from './template-builds';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import { formatBytes } from '#lib/shared/format-bytes.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	const POLL_MS = 3000;
	const DOWNLOAD = 'download';

	interface Props {
		cluster: string;
		/** Called when a build ends, to reload the templates. */
		onBuilt: () => void;
	}

	let { cluster, onBuilt }: Props = $props();

	const session = getSessionContext();
	const auditor = $derived(session?.role === 'auditor');

	let builds = $state.raw<TemplateBuild[]>([]);
	const latest = $derived(builds[0]);
	const running = $derived(builds.some(isRunning));

	let open = $state(false);
	let options = $state.raw<CloudImageOptions | null>(null);
	let loadError = $state<string | null>(null);
	let starting = $state(false);
	let startError = $state<string | null>(null);

	/** Index of an image in `options.images`, or DOWNLOAD. */
	let source = $state('');
	/** Index of a storage in `options.importStorages`. */
	let target = $state('0');
	let url = $state('');
	let checksum = $state('');
	let name = $state('');
	let suggested = '';
	let diskStorage = $state('');
	let bridge = $state('');

	const image = $derived(source === DOWNLOAD ? undefined : options?.images[Number(source)]);
	const importStorage = $derived(options?.importStorages[Number(target)]);
	const node = $derived(source === DOWNLOAD ? importStorage?.node : image?.node);
	const diskStorages = $derived(namesOn(options?.diskStorages, node));
	const bridges = $derived(namesOn(options?.bridges, node));
	const ready = $derived(options !== null && options.importStorages.length > 0);
	const unapproved = $derived(node !== undefined && (diskStorages.length === 0 || bridges.length === 0));

	const steps: Record<BuildStep, () => string> = {
		download: m['admin.cloudImages.stepDownload'],
		import: m['admin.cloudImages.stepImport'],
		convert: m['admin.cloudImages.stepConvert'],
		done: m['admin.cloudImages.stepDone'],
		failed: m['admin.cloudImages.stepFailed']
	};

	function namesOn(resources: NodeResource[] | undefined, wanted: string | undefined): string[] {
		return (resources ?? []).filter((resource) => resource.node === wanted).map((resource) => resource.name);
	}

	// Another node has other storages and bridges.
	$effect(() => {
		if (!diskStorages.includes(diskStorage)) diskStorage = diskStorages[0] ?? '';
		if (!bridges.includes(bridge)) bridge = bridges[0] ?? '';
	});

	async function loadBuilds(wanted: string): Promise<void> {
		try {
			const rows = await fetchTemplateBuilds(wanted);
			if (wanted !== cluster) return;
			const ended = running && !rows.some(isRunning);
			builds = rows;
			if (ended) onBuilt();
		} catch {
			// The next poll retries.
		}
	}

	$effect(() => {
		if (cluster === '') return;
		builds = [];
		void loadBuilds(cluster);
	});

	$effect(() => {
		if (!running) return;
		const wanted = cluster;
		const timer = setInterval(() => void loadBuilds(wanted), POLL_MS);
		return () => clearInterval(timer);
	});

	function suggest(): void {
		const next = suggestTemplateName(source === DOWNLOAD ? url : (image?.file ?? ''));
		if (name === suggested) name = next;
		suggested = next;
	}

	async function show(): Promise<void> {
		options = null;
		loadError = startError = null;
		url = checksum = name = suggested = '';
		target = '0';
		open = true;
		try {
			options = await fetchCloudImageOptions(cluster);
			source = options.images.length > 0 ? '0' : DOWNLOAD;
			suggest();
		} catch (err) {
			loadError = err instanceof ApiRequestError ? err.message : m['admin.cloudImages.errorLoad']();
		}
	}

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
				bridge
			});
			builds = [build, ...builds];
			open = false;
		} catch (err) {
			startError = err instanceof ApiRequestError ? err.message : m['admin.cloudImages.errorStart']();
		} finally {
			starting = false;
		}
	}
</script>

<section class="mb-6" aria-labelledby="cloud-images-title" data-testid="cloud-images">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="max-w-2xl">
			<h2 id="cloud-images-title" class="text-lg font-semibold">{m['admin.cloudImages.title']()}</h2>
			<p class="mt-1 text-sm text-muted-foreground">{m['admin.cloudImages.description']()}</p>
		</div>
		{#if !auditor}
			<Button variant="secondary" onclick={() => void show()} disabled={running} data-testid="cloud-image-add">
				{m['admin.cloudImages.add']()}
			</Button>
		{/if}
	</div>
	{#if latest}
		<div class="mt-4" data-testid="cloud-image-build">
			<Alert tone={latest.step === 'failed' ? 'error' : 'info'} role="status">
				<p><strong>{latest.name}</strong>: {steps[latest.step]()}</p>
				{#if latest.error}
					<p class="mt-1 whitespace-pre-line break-words text-sm">{latest.error}</p>
				{/if}
			</Alert>
		</div>
	{/if}
</section>

<Dialog bind:open labelledBy="cloud-image-dialog-title" onClose={() => (open = false)} size="lg">
	<h2 id="cloud-image-dialog-title" class="mb-4 text-lg font-semibold">{m['admin.cloudImages.add']()}</h2>
	{#if loadError}
		<Alert tone="error" role="alert">{loadError}</Alert>
	{:else if options === null}
		<p class="text-sm text-muted-foreground" role="status">{m['common.loading']()}</p>
	{:else if !ready}
		<Alert tone="warning" role="status">{m['admin.cloudImages.noStorage']()}</Alert>
	{:else}
		<form class="grid gap-4" onsubmit={start}>
			<FormField label={m['admin.cloudImages.image']()} required>
				{#snippet children({ id, describedBy })}
					<Select
						{id}
						{describedBy}
						bind:value={source}
						onchange={suggest}
						options={[
							...(options?.images ?? []).map((item, index) => ({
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
							oninput={suggest}
							placeholder="https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2"
							autocomplete="off"
							required
						/>
					{/snippet}
				</FormField>
				<FormField label={m['admin.cloudImages.checksum']()} hint={m['admin.cloudImages.checksumHint']()} optional>
					{#snippet children({ id, describedBy })}
						<TextField {id} {describedBy} bind:value={checksum} autocomplete="off" />
					{/snippet}
				</FormField>
				<FormField label={m['admin.cloudImages.target']()} required>
					{#snippet children({ id, describedBy })}
						<Select
							{id}
							{describedBy}
							bind:value={target}
							options={(options?.importStorages ?? []).map((item, index) => ({ value: String(index), label: `${item.node} / ${item.name}` }))}
							required
						/>
					{/snippet}
				</FormField>
			{/if}
			<FormField label={m['admin.cloudImages.name']()} hint={m['admin.cloudImages.nameHint']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={name} maxlength={63} autocomplete="off" required />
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
			{#if startError}
				<Alert tone="error" role="alert">{startError}</Alert>
			{/if}
			<div class="flex justify-end gap-2">
				<Button type="button" variant="ghost" onclick={() => (open = false)}>{m['common.cancel']()}</Button>
				<Button type="submit" loading={starting} disabled={unapproved} data-testid="cloud-image-start">{m['admin.cloudImages.start']()}</Button>
			</div>
		</form>
	{/if}
</Dialog>
