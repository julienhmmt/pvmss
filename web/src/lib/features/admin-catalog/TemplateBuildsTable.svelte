<script lang="ts">
	/** Progress and outcome of the last templates built from cloud images. */
	import { isRunning, type BuildStep, type TemplateBuild } from './template-builds';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { m } from '#lib/paraglide/messages.js';

	let { builds }: { builds: readonly TemplateBuild[] } = $props();

	const steps: Record<BuildStep, () => string> = {
		download: m['admin.cloudImages.stepDownload'],
		import: m['admin.cloudImages.stepImport'],
		convert: m['admin.cloudImages.stepConvert'],
		done: m['admin.cloudImages.stepDone'],
		failed: m['admin.cloudImages.stepFailed']
	};

	function tone(build: TemplateBuild): 'ok' | 'error' | 'info' {
		if (build.step === 'done') return 'ok';
		return build.step === 'failed' ? 'error' : 'info';
	}
</script>

<table class="pv-table pv-responsive-table">
	<caption class="sr-only">{m['admin.cloudImages.builds']()}</caption>
	<thead>
		<tr>
			<th scope="col">{m['admin.cloudImages.template']()}</th>
			<th scope="col">{m['admin.cloudImages.image']()}</th>
			<th scope="col">{m['admin.cloudImages.startedAt']()}</th>
			<th scope="col">{m['common.status']()}</th>
		</tr>
	</thead>
	<tbody>
		{#each builds as build (build.id)}
			<tr data-testid="cloud-image-build">
				<td class="font-medium" data-label={m['admin.cloudImages.template']()}>{build.name}</td>
				<td class="font-mono break-all" data-label={m['admin.cloudImages.image']()}>{build.image}</td>
				<td class="whitespace-nowrap" data-label={m['admin.cloudImages.startedAt']()}>{formatDateTime(build.startedAt, 'short')}</td>
				<td data-label={m['common.status']()}>
					<div role="status">
						<Pill tone={tone(build)} label={steps[build.step]()} pending={isRunning(build)} />
						{#if build.error}
							<p class="mt-1.5 max-w-prose text-xs break-words whitespace-pre-line text-muted-foreground">{build.error}</p>
						{/if}
					</div>
				</td>
			</tr>
		{/each}
	</tbody>
</table>
