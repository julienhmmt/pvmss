<script lang="ts">
	/** Search and filters of the cloud images, laid out as on the ISOs page. */
	import type { CloudImagesStore } from './cloud-images.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	let { store }: { store: CloudImagesStore } = $props();
</script>

<div class="flex min-w-0 flex-1 basis-64 flex-wrap items-center gap-3">
	<TextField
		type="search"
		class="w-full sm:w-64"
		placeholder={m['admin.isos.searchPlaceholder']()}
		aria-label={m['admin.isos.searchPlaceholder']()}
		bind:value={store.search}
		data-testid="cloud-image-search"
	/>
	<Select
		class="w-full sm:w-44"
		aria-label={m['common.storage']()}
		options={[{ value: '', label: m['admin.isos.filterStorage']() }, ...store.storageNames]}
		bind:value={store.storageFilter}
		data-testid="cloud-image-storage-filter"
	/>
	<Select
		class="w-full sm:w-44"
		aria-label={m['common.node']()}
		options={[{ value: '', label: m['admin.isos.filterNode']() }, ...store.nodeNames]}
		bind:value={store.nodeFilter}
		data-testid="cloud-image-node-filter"
	/>
	{#if store.filtering}
		<Button variant="secondary" size="sm" onclick={() => store.resetFilters()} data-testid="cloud-image-reset-filters">
			{m['admin.isos.resetFilters']()}
		</Button>
	{/if}
</div>
<span class="ml-auto shrink-0 text-xs whitespace-nowrap text-muted-foreground" role="status" data-testid="cloud-image-count">
	{m['admin.cloudImages.resultCount']({ count: store.filtered.length })}
</span>
