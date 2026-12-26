<script lang="ts">
	/** Cloud images found on the cluster's storages, each one a template to build. */
	import type { CloudImage } from './template-builds';
	import { formatBytes } from '#lib/shared/format-bytes.js';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		images: readonly CloudImage[];
		/** Address of the form that builds a template from an image. */
		formHref: (image: CloudImage) => string;
		readonly: boolean;
	}

	let { images, formHref, readonly }: Props = $props();
</script>

<table class="pv-table pv-responsive-table">
	<caption class="sr-only">{m['admin.cloudImages.heading']()}</caption>
	<thead>
		<tr>
			<th scope="col">{m['admin.catalog.file']()}</th>
			<th scope="col">{m['common.storage']()}</th>
			<th scope="col">{m['common.node']()}</th>
			<th scope="col">{m['admin.catalog.size']()}</th>
			{#if !readonly}<th scope="col"><span class="sr-only">{m['common.actions']()}</span></th>{/if}
		</tr>
	</thead>
	<tbody>
		{#each images as image (`${image.node}:${image.storage}:${image.file}`)}
			<tr class="transition-colors hover:bg-muted/40" data-testid="cloud-image-row">
				<td class="font-mono break-all" data-label={m['admin.catalog.file']()}>{image.file}</td>
				<td class="font-mono" data-label={m['common.storage']()}>{image.storage}</td>
				<td class="font-mono" data-label={m['common.node']()}>{image.node}</td>
				<td class="whitespace-nowrap" data-label={m['admin.catalog.size']()}>{formatBytes(image.sizeBytes)}</td>
				{#if !readonly}
					<td class="text-right">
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
		{/each}
	</tbody>
</table>
