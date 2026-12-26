<script lang="ts">
	/** Cloud images found on the cluster's storages, each one a template to build. */
	import type { CloudImageColumn } from './cloud-images.svelte';
	import type { CloudImage } from './template-builds';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import TableHeader from '#lib/shared/ui/TableHeader.svelte';
	import { formatBytes } from '#lib/shared/format-bytes.js';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		images: readonly CloudImage[];
		/** Address of the form that builds a template from an image. */
		formHref: (image: CloudImage) => string;
		readonly: boolean;
		sortBy: CloudImageColumn;
		sortDir: 'asc' | 'desc';
		onSort: (column: CloudImageColumn) => void;
	}

	let { images, formHref, readonly, sortBy, sortDir, onSort }: Props = $props();
</script>

<table class="pv-table pv-responsive-table">
	<caption class="sr-only">{m['admin.cloudImages.heading']()}</caption>
	<thead>
		<tr>
			<TableHeader text={m['admin.catalog.file']()} column="file" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['common.storage']()} column="storage" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['common.node']()} column="node" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['admin.catalog.size']()} column="size" activeColumn={sortBy} {sortDir} {onSort} />
			{#if !readonly}<th scope="col"><span class="sr-only">{m['common.actions']()}</span></th>{/if}
		</tr>
	</thead>
	<tbody>
		{#each images as image (`${image.nodes.join()}:${image.storage}:${image.file}`)}
			<tr class="transition-colors hover:bg-muted/40" data-testid="cloud-image-row">
				<td class="font-mono [overflow-wrap:anywhere] xl:min-w-52" data-label={m['admin.catalog.file']()}>{image.file}</td>
				<td class="font-mono" data-label={m['common.storage']()}>
					<span class="inline-flex flex-wrap items-center gap-2">
						{image.storage}
						{#if image.shared}
							<Pill tone="info" dot={false} label={m['admin.nodeDetails.shared']()} class="font-sans" />
						{/if}
					</span>
				</td>
				<td class="font-mono" data-label={m['common.node']()}>
					<span>
						{#each image.nodes as node (node)}<span class="block whitespace-nowrap">{node}</span>{/each}
					</span>
				</td>
				<td class="whitespace-nowrap" data-label={m['admin.catalog.size']()}>{formatBytes(image.sizeBytes)}</td>
				{#if !readonly}
					<td class="text-right whitespace-nowrap">
						<ButtonLink
							href={formHref(image)}
							variant="secondary"
							size="sm"
							label={m['admin.cloudImages.addFrom']({ file: image.file })}
							data-testid="cloud-image-add"
						>
							{m['admin.cloudImages.add']()}
						</ButtonLink>
					</td>
				{/if}
			</tr>
		{:else}
			<tr>
				<td colspan={readonly ? 4 : 5} class="p-0">
					<EmptyState title={m['admin.cloudImages.noMatchTitle']()} description={m['admin.isos.noMatchDescription']()} />
				</td>
			</tr>
		{/each}
	</tbody>
</table>
