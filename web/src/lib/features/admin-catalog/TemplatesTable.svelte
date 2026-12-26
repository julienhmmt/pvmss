<script lang="ts">
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import type { AdminTemplate, AdminTemplatePatch, TemplateSortColumn } from './admin-catalog.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import Menu from '#lib/shared/ui/Menu.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import TableHeader from '#lib/shared/ui/TableHeader.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ApprovalCell from './ApprovalCell.svelte';
	import TemplateEditForm from './TemplateEditForm.svelte';
	import TemplateDetailsRow from './TemplateDetailsRow.svelte';
	import TemplateHealthBadges from './TemplateHealthBadges.svelte';
	import { TEMPLATE_TABLE_COLUMNS, formatMemory, templateVCPUs, templateWarnings } from './template-view';
	import { m } from '#lib/paraglide/messages.js';

	const session = getSessionContext();
	/** Auditors get the list only. Operators edit; administrators also delete. */
	const auditor = $derived(session?.role === 'auditor');
	const canDelete = $derived(!session?.restricted);

	interface Props {
		templates: AdminTemplate[];
		toggling: string | null;
		onToggle: (vmid: number, enabled: boolean) => void;
		onRemove: (vmid: number) => void;
		/** Deletes the template itself from Proxmox. */
		onDelete: (template: AdminTemplate) => void;
		onEdit: (template: AdminTemplate) => void;
		/** The row whose edit form is expanded under it, if any. */
		editingVmid: number | null;
		saving: boolean;
		onSave: (patch: AdminTemplatePatch) => void;
		onCancelEdit: () => void;
		sortBy: TemplateSortColumn;
		sortDir: 'asc' | 'desc';
		onSort: (column: TemplateSortColumn) => void;
	}

	let {
		templates,
		toggling,
		onToggle,
		onRemove,
		onDelete,
		onEdit,
		editingVmid,
		saving,
		onSave,
		onCancelEdit,
		sortBy,
		sortDir,
		onSort
	}: Props = $props();

	/** The row whose details are expanded under it, if any (one at a time). */
	let detailsVmid = $state<number | null>(null);

	function toggleDetails(vmid: number): void {
		detailsVmid = detailsVmid === vmid ? null : vmid;
	}
</script>

<!-- The panels under a row fit the visible width, even when the table scrolls. -->
<table class="pv-table pv-responsive-table">
	<caption class="sr-only">{m['admin.templates.heading']()}</caption>
	<thead>
		<tr>
			<TableHeader text={m['admin.templates.vmid']()} column="vmid" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['admin.templates.name']()} column="name" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['common.node']()} column="node" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader text={m['common.cpu']()} column="cpu" activeColumn={sortBy} {sortDir} {onSort} numeric />
			<TableHeader text={m['common.memory']()} column="memory" activeColumn={sortBy} {sortDir} {onSort} numeric />
			<TableHeader text={m['admin.templates.disk']()} column="disk" activeColumn={sortBy} {sortDir} {onSort} />
			<TableHeader
				text={m['admin.catalog.statusColumn']()}
				tooltip={m['admin.catalog.tooltip.statusColumn']()}
				column="enabled"
				activeColumn={sortBy}
				{sortDir}
				{onSort}
			/>
			<TableHeader text={m['common.actions']()} />
		</tr>
	</thead>
	<tbody>
		{#each templates as tmpl (tmpl.vmid)}
			<tr class="group transition-colors hover:bg-muted/40 {tmpl.missing || tmpl.diskUnreadable ? 'opacity-60' : ''}" data-testid="template-row">
				<td class="font-mono" data-label={m['admin.templates.vmid']()}>{tmpl.vmid}</td>
				<td data-label={m['admin.templates.name']()}>
					<span class="flex flex-wrap items-center gap-2">
						<span data-testid="template-name">{tmpl.name !== '' ? tmpl.name : `VMID ${tmpl.vmid}`}</span>
						{#if tmpl.missing}
							<Pill tone="error" dot={false} label={m['admin.catalog.missingBadge']()} data-testid="template-missing-badge" />
						{:else if tmpl.diskUnreadable}
							<Pill tone="off" dot={false} label={m['admin.templates.unreadableBadge']()} data-testid="template-unreadable-badge" />
						{/if}
						{#if tmpl.overrideDiscovery}
							<Pill tone="off" dot={false} label={m['admin.templates.overrideBadge']()} data-testid="template-override-badge" />
						{/if}
						<TemplateHealthBadges warnings={templateWarnings(tmpl)} />
					</span>
					{#if tmpl.description !== ''}
						<span class="block max-w-48 truncate text-xs text-muted-foreground" title={tmpl.description} data-testid="template-description">
							{tmpl.description}
						</span>
					{/if}
				</td>
				<td class="font-mono" data-label={m['common.node']()}>{tmpl.node}</td>
				<td class="whitespace-nowrap tabular-nums" data-label={m['common.cpu']()} title={m['admin.templates.cpuTooltip']({ sockets: tmpl.sockets, cores: tmpl.cores })}>
					{m['admin.templates.cpuValue']({ count: templateVCPUs(tmpl) })}
				</td>
				<td class="whitespace-nowrap tabular-nums" data-label={m['common.memory']()}>{formatMemory(tmpl.memoryMB)}</td>
				<td class="whitespace-nowrap" data-label={m['admin.templates.disk']()}>
					<div>
						<span class="block">{tmpl.diskSizeGB} GB</span>
						<span class="block text-xs text-muted-foreground">{tmpl.diskStorage}</span>
					</div>
				</td>
				<td data-label={m['admin.catalog.statusColumn']()}>
					<ApprovalCell
						enabled={tmpl.enabled}
						name={tmpl.name}
						pending={toggling === `template:${tmpl.vmid}`}
						missing={tmpl.missing}
						disabled={tmpl.diskUnreadable && !tmpl.enabled}
						onToggle={() => onToggle(tmpl.vmid, !tmpl.enabled)}
					/>
				</td>
				<td class="whitespace-nowrap" data-label={m['common.actions']()}>
					<div class="flex items-center justify-end gap-2">
						{#if !tmpl.missing && !auditor}
							<Button
								variant="secondary"
								size="sm"
								aria-expanded={detailsVmid === tmpl.vmid}
								aria-controls="template-details-{tmpl.vmid}"
								onclick={() => toggleDetails(tmpl.vmid)}
								data-testid="template-details-toggle"
							>
								{m['admin.templates.details']()}
							</Button>
							{#if !tmpl.diskUnreadable}
								<Button
									variant="secondary"
									size="sm"
									aria-expanded={editingVmid === tmpl.vmid}
									aria-controls="template-edit-{tmpl.vmid}"
									onclick={() => (editingVmid === tmpl.vmid ? onCancelEdit() : onEdit(tmpl))}
									data-testid="template-edit"
								>
									{m['admin.templates.edit']()}
								</Button>
							{/if}
						{/if}
						{#if canDelete}
							{#if tmpl.missing}
								<Button variant="ghost" size="sm" onclick={() => onRemove(tmpl.vmid)} data-testid="template-remove">
									{m['admin.templates.remove']()}
								</Button>
							{:else}
								<Menu
									label={m['admin.templates.moreActions']({ name: tmpl.name })}
									size="sm"
									testId="template-more"
									items={[{ label: m['common.delete'](), destructive: true, onclick: () => onDelete(tmpl), testId: 'template-delete' }]}
								/>
							{/if}
						{/if}
					</div>
				</td>
			</tr>
			{#if detailsVmid === tmpl.vmid && !auditor}
				<tr id="template-details-{tmpl.vmid}">
					<td colspan={TEMPLATE_TABLE_COLUMNS}>
						<div class="sticky left-4 w-[calc(100cqw-2rem)]">
							<TemplateDetailsRow template={tmpl} />
						</div>
					</td>
				</tr>
			{/if}
			{#if editingVmid === tmpl.vmid}
				<tr id="template-edit-{tmpl.vmid}" class="bg-muted/40">
					<td colspan={TEMPLATE_TABLE_COLUMNS} class="px-4 py-4">
						<div class="sticky left-4 w-[calc(100cqw-2rem)]">
							{#key tmpl.vmid}
								<TemplateEditForm template={tmpl} {saving} onClose={onCancelEdit} {onSave} />
							{/key}
						</div>
					</td>
				</tr>
			{/if}
		{:else}
			<tr>
				<td colspan={TEMPLATE_TABLE_COLUMNS} class="p-0">
					<EmptyState title={m['admin.catalog.noTemplates']()} />
				</td>
			</tr>
		{/each}
	</tbody>
</table>
