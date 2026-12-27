<script lang="ts">
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import TableCard from '#lib/shared/ui/TableCard.svelte';
	import TableSkeleton from '#lib/shared/ui/TableSkeleton.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';
	import AnnouncementForm from './AnnouncementForm.svelte';
	import {
		announcementPhase,
		startsBlocking,
		type AdminAnnouncement,
		type AdminAnnouncementsStore,
		type AnnouncementInput,
		type AnnouncementPhase
	} from './admin-announcements.svelte.js';

	interface Props {
		store: AdminAnnouncementsStore;
		/** Auditors read the list only. */
		readOnly?: boolean;
		/** Called after a change, so the banners on screen follow at once. */
		onChanged?: () => void;
	}

	let { store, readOnly = false, onChanged }: Props = $props();
	const toast = getToastContext();

	interface PendingSave {
		input: AnnouncementInput;
		id: number | null;
	}

	let formOpen = $state(false);
	let editing = $state.raw<AdminAnnouncement | null>(null);
	let pendingBlock = $state.raw<PendingSave | null>(null);
	let pendingDelete = $state.raw<AdminAnnouncement | null>(null);

	const PHASES: Record<AnnouncementPhase, { tone: 'ok' | 'info' | 'off'; label: () => string }> = {
		active: { tone: 'ok', label: m['admin.announcements.stateActive'] },
		scheduled: { tone: 'info', label: m['admin.announcements.stateScheduled'] },
		ended: { tone: 'off', label: m['admin.announcements.stateEnded'] },
		off: { tone: 'off', label: m['admin.announcements.stateOff'] }
	};
	const SEVERITIES = {
		info: { tone: 'info', label: m['announcement.severity.info'] },
		warning: { tone: 'warn', label: m['announcement.severity.warning'] },
		critical: { tone: 'error', label: m['announcement.severity.critical'] }
	} as const;

	function openForm(item: AdminAnnouncement | null): void {
		store.saveError = null;
		editing = item;
		formOpen = true;
	}

	function closeForm(): void {
		formOpen = false;
		store.saveError = null;
	}

	/** Asks first when the change locks users out right now. */
	function requestSave(input: AnnouncementInput, previous: AdminAnnouncement | null): void {
		const save = { input, id: previous?.id ?? null };
		if (startsBlocking(input, previous)) pendingBlock = save;
		else void applySave(save);
	}

	async function applySave({ input, id }: PendingSave): Promise<void> {
		pendingBlock = null;
		if (!(await store.save(input, id))) return;
		formOpen = false;
		toast.success(m['admin.announcements.saved']());
		onChanged?.();
	}

	async function confirmDelete(): Promise<void> {
		const target = pendingDelete;
		if (target === null) return;
		pendingDelete = null;
		if (!(await store.remove(target.id))) return;
		toast.success(m['admin.announcements.deleted']());
		onChanged?.();
	}

	const rowLabel = (action: string, item: AdminAnnouncement): string => m['admin.announcements.rowLabel']({ action, message: item.message });
</script>

{#snippet newButton()}
	<Button data-shortcut="new" onclick={() => openForm(null)}>{m['admin.announcements.new']()}</Button>
{/snippet}

<PageHeader title={m['chrome.adminNav.announcements']()} eyebrow={m['chrome.adminNav.system']()} description={m['admin.announcements.description']()}>
	{#snippet actions()}
		{#if !readOnly && store.items.length > 0}{@render newButton()}{/if}
	{/snippet}
</PageHeader>

{#if store.loading}
	<div role="status" class="sr-only">{m['common.loading']()}</div>
	<TableSkeleton columns={5} />
{:else}
	{#if store.error}<Alert class="mb-4">{store.error}</Alert>{/if}
	{#if store.saveError && !formOpen}<Alert class="mb-4">{store.saveError}</Alert>{/if}

	{#if store.items.length > 0}
		<TableCard>
			<table class="pv-table pv-responsive-table">
				<caption class="sr-only">{m['chrome.adminNav.announcements']()}</caption>
				<thead>
					<tr>
						<th class="font-medium">{m['admin.announcements.message']()}</th>
						<th class="font-medium">{m['common.type']()}</th>
						<th class="font-medium">{m['admin.announcements.period']()}</th>
						<th class="font-medium">{m['common.status']()}</th>
						{#if !readOnly}<th class="font-medium">{m['common.actions']()}</th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each store.items as item (item.id)}
						{const phase = $derived(PHASES[announcementPhase(item)])}
						{const toggle = $derived(item.enabled ? m['admin.announcements.turnOff']() : m['admin.announcements.turnOn']())}
						<tr>
							<td class="max-w-md whitespace-pre-line wrap-anywhere" data-label={m['admin.announcements.message']()}>{item.message}</td>
							<td data-label={m['common.type']()}>
								{#if item.blocksAccess}
									<Pill tone="warn" dot={false} label={m['admin.announcements.maintenance']()} />
								{:else}
									<Pill tone={SEVERITIES[item.severity].tone} dot={false} label={SEVERITIES[item.severity].label()} />
								{/if}
							</td>
							<td class="text-sm" data-label={m['admin.announcements.period']()}>
								<div class="grid gap-0.5">
									{#if item.startsAt}<span>{m['admin.announcements.from']({ time: formatDateTime(item.startsAt, 'short') })}</span>{/if}
									{#if item.endsAt}<span>{m['admin.announcements.until']({ time: formatDateTime(item.endsAt, 'short') })}</span>{/if}
									{#if !item.startsAt && !item.endsAt}<span class="text-muted-foreground">{m['admin.announcements.always']()}</span>{/if}
								</div>
							</td>
							<td data-label={m['common.status']()}><Pill tone={phase.tone} label={phase.label()} /></td>
							{#if !readOnly}
								<td data-label={m['common.actions']()}>
									<div class="flex flex-wrap gap-2">
										<Button variant="secondary" size="sm" disabled={store.saving} label={rowLabel(toggle, item)} onclick={() => requestSave({ ...item, enabled: !item.enabled }, item)}>{toggle}</Button>
										<Button variant="secondary" size="sm" label={rowLabel(m['common.edit'](), item)} onclick={() => openForm(item)}>{m['common.edit']()}</Button>
										<Button variant="destructive" size="sm" label={rowLabel(m['common.delete'](), item)} onclick={() => (pendingDelete = item)}>{m['common.delete']()}</Button>
									</div>
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</TableCard>
	{:else if !store.error}
		<EmptyState title={m['admin.announcements.emptyTitle']()} description={m['admin.announcements.emptyBody']()}>
			{#snippet actions()}
				{#if !readOnly}{@render newButton()}{/if}
			{/snippet}
		</EmptyState>
	{/if}
{/if}

<Dialog open={formOpen} placement="side" size="lg" labelledBy="announcement-form-title" onClose={closeForm}>
	<h2 id="announcement-form-title" class="mb-4 text-lg font-semibold">
		{editing ? m['admin.announcements.editTitle']() : m['admin.announcements.new']()}
	</h2>
	<AnnouncementForm initial={editing} saving={store.saving} error={store.saveError} onSave={(input) => requestSave(input, editing)} onCancel={closeForm} />
</Dialog>

<ConfirmDialog
	open={pendingBlock !== null}
	title={m['admin.announcements.blockTitle']()}
	message={m['admin.announcements.blockBody']()}
	confirmLabel={m['admin.announcements.blockConfirm']()}
	cancelLabel={m['common.cancel']()}
	testId="announcement-block-confirm"
	onConfirm={() => pendingBlock && void applySave(pendingBlock)}
	onClose={() => (pendingBlock = null)}
/>

<ConfirmDialog
	open={pendingDelete !== null}
	title={m['admin.announcements.deleteTitle']()}
	message={pendingDelete?.blocksAccess && announcementPhase(pendingDelete) === 'active' ? m['admin.announcements.deleteMaintenanceBody']() : m['admin.announcements.deleteBody']()}
	confirmLabel={m['common.delete']()}
	cancelLabel={m['common.cancel']()}
	testId="announcement-delete-confirm"
	onConfirm={() => void confirmDelete()}
	onClose={() => (pendingDelete = null)}
/>
