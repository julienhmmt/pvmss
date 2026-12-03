<script lang="ts">
	/**
	 * TemplateDetailsRow - the facts of one template the row cannot show,
	 * grouped for scanning. Read-only; edits stay in TemplateEditForm. The
	 * description appears only when the row clipped it, and empty values are
	 * left out rather than shown as "none".
	 */
	import type { AdminTemplate } from './admin-catalog.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { formatMemory, isDescriptionClipped, templateVCPUs } from './template-view';

	interface Props {
		template: AdminTemplate;
	}

	let { template }: Props = $props();

	const hasDisks = $derived(template.diskCount > 0);
	const hasNics = $derived(template.networkInterfaces.length > 0);
	const hasTags = $derived(template.tags.length > 0);
	const clipped = $derived(isDescriptionClipped(template.description));

	const yesNo = (value: boolean): string => (value ? m['common.yes']() : m['common.no']());
</script>

{#snippet flag(on: boolean, label: string)}
	<span
		class="inline-flex h-6 items-center gap-1.5 rounded-control border px-2 text-xs font-medium {on
			? 'border-success-soft-border bg-success-soft text-success-soft-foreground'
			: 'border-border bg-muted text-muted-foreground'}"
	>
		<svg
			class="h-3.5 w-3.5"
			viewBox="0 0 24 24"
			fill="none"
			stroke="currentColor"
			stroke-width="2.5"
			stroke-linecap="round"
			stroke-linejoin="round"
			aria-hidden="true"
		>
			{#if on}
				<path d="M5 12.5l4.5 4.5L19 7.5" />
			{:else}
				<path d="M6 6l12 12M18 6L6 18" />
			{/if}
		</svg>
		{label}
	</span>
{/snippet}

<section
	class="rounded-lg border border-border-subtle bg-muted/40 p-4 sm:ml-6"
	aria-label={m['admin.templates.details']()}
	data-testid="template-details"
>
	{#if clipped}
		<p class="mb-4 text-sm break-words whitespace-pre-line" data-testid="template-details-description">
			{template.description}
		</p>
	{/if}
	<div class="grid grid-cols-[repeat(auto-fit,minmax(16rem,1fr))] gap-x-8 gap-y-5">
		<div class="min-w-0">
			<h3 class="mb-2 border-b border-border-subtle pb-1.5 text-sm font-semibold">{m['admin.templates.groupCompute']()}</h3>
			<dl class="space-y-3 text-sm">
				{#if template.osType !== ''}
					<div>
						<dt class="eyebrow text-muted-foreground">{m['admin.templates.osType']()}</dt>
						<dd class="mt-0.5 font-mono break-all">{template.osType}</dd>
					</div>
				{/if}
				<div>
					<dt class="eyebrow text-muted-foreground">{m['common.cpu']()}</dt>
					<dd class="mt-0.5 tabular-nums">
						{m['admin.templates.cpuValue']({ count: templateVCPUs(template) })}
						<span class="text-muted-foreground">({m['admin.templates.cpuTooltip']({ sockets: template.sockets, cores: template.cores })})</span>
					</dd>
				</div>
				<div>
					<dt class="eyebrow text-muted-foreground">{m['common.memory']()}</dt>
					<dd class="mt-0.5 tabular-nums">{formatMemory(template.memoryMB)}</dd>
				</div>
			</dl>
		</div>
		{#if hasDisks || hasNics}
			<div class="min-w-0">
				<h3 class="mb-2 border-b border-border-subtle pb-1.5 text-sm font-semibold">{m['admin.templates.groupStorageNetwork']()}</h3>
				<dl class="space-y-3 text-sm">
					{#if hasDisks}
						<div>
							<dt class="eyebrow text-muted-foreground">{m['admin.templates.disks']()}</dt>
							<dd class="mt-0.5 tabular-nums">
								{m['admin.templates.disksValue']({ count: template.diskCount })} · {m['admin.templates.diskTotal']({ sizeGB: template.diskTotalGB })}
							</dd>
						</div>
					{/if}
					{#if hasNics}
						<div>
							<dt class="eyebrow text-muted-foreground">{m['admin.templates.networks']()}</dt>
							<dd class="mt-1">
								<ul class="flex flex-wrap gap-1.5">
									{#each template.networkInterfaces as nic (nic.index)}
										<li class="inline-flex flex-wrap items-center gap-x-1.5 rounded-control border border-border bg-card px-2 py-1 text-xs">
											<span class="font-mono">{nic.bridge}</span>
											<span class="text-muted-foreground">{nic.model}</span>
											<span class="text-muted-foreground">
												{nic.vlan !== null ? m['admin.templates.nicVlan']({ vlan: nic.vlan }) : m['admin.templates.nicUntagged']()}
											</span>
										</li>
									{/each}
								</ul>
							</dd>
						</div>
					{/if}
				</dl>
			</div>
		{/if}
		<div class="min-w-0">
			<h3 class="mb-2 border-b border-border-subtle pb-1.5 text-sm font-semibold">{m['admin.templates.groupGuest']()}</h3>
			<dl class="space-y-3 text-sm">
				<div>
					<dt class="eyebrow text-muted-foreground">{m['admin.templates.guestAgent']()}</dt>
					<dd class="mt-1">{@render flag(template.agent, yesNo(template.agent))}</dd>
				</div>
				<div>
					<dt class="eyebrow text-muted-foreground">{m['admin.templates.cloudInit']()}</dt>
					<dd class="mt-1">{@render flag(template.cloudInitCapable, yesNo(template.cloudInitCapable))}</dd>
				</div>
				{#if hasTags}
					<div>
						<dt class="eyebrow text-muted-foreground">{m['admin.templates.tags']()}</dt>
						<dd class="mt-1">
							<span class="flex flex-wrap gap-1">
								{#each template.tags as tag (tag)}
									<Pill tone="off" dot={false} label={tag} />
								{/each}
							</span>
						</dd>
					</div>
				{/if}
			</dl>
		</div>
	</div>
</section>
