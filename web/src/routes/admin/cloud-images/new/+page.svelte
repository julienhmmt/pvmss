<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { CloudImagesStore } from '#lib/features/admin-catalog/cloud-images.svelte.js';
	import CloudImageForm from '#lib/features/admin-catalog/CloudImageForm.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Skeleton from '#lib/shared/ui/Skeleton.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = new CloudImagesStore();
	const toast = getToastContext();
	const listHref = resolve('/admin/cloud-images');

	const initial = $derived.by(() => {
		const wanted = page.url.searchParams;
		return (store.options?.images ?? []).find(
			(image) => image.nodes.includes(wanted.get('node') ?? '') && image.storage === wanted.get('storage') && image.file === wanted.get('file')
		);
	});

	// The form names the cluster when there are several: it is chosen on the list.
	const clusterName = $derived(
		store.clusterOptions.length > 1 ? store.clusterOptions.find((option) => option.name === store.cluster)?.displayName : undefined
	);

	onMount(() => void store.load());
	$effect(() => store.follow());

	function started(name: string): void {
		toast.success(m['admin.cloudImages.started']({ name }));
		void goto(listHref);
	}
</script>

<svelte:head>
	<title>{m['admin.cloudImages.newTitle']()}</title>
</svelte:head>

<div class="mx-auto max-w-reading">
	<PageHeader title={m['admin.cloudImages.newHeading']()} {...clusterName === undefined ? {} : { eyebrow: clusterName }} back={{ href: listHref, label: m['admin.cloudImages.heading']() }} />

	{#if store.error}
		<Alert>{store.error}</Alert>
	{:else if store.options === null}
		<div role="status" class="sr-only">{m['common.loading']()}</div>
		<Skeleton class="h-96 w-full" />
	{:else if store.options.importStorages.length === 0}
		<Alert tone="warning" role="status">{m['admin.cloudImages.noStorage']()}</Alert>
	{:else}
		{#if store.running}
			<Alert tone="info" role="status" class="mb-4">{m['admin.cloudImages.busy']()}</Alert>
		{/if}
		<CloudImageForm cluster={store.cluster} options={store.options} {initial} busy={store.running} cancelHref={listHref} onStarted={started} />
	{/if}
</div>
