<script lang="ts">
	import { normalizeVmName, willLowercaseVmName } from './vm-name';
	import { formatDate } from '#lib/shared/format-date.js';
	import { getVmDetailContext } from './detail.svelte';
	import VmActionBar from './VmActionBar.svelte';
	import MigrateDialog from '#lib/features/admin-migration/MigrateDialog.svelte';
	import DeleteVmDialog from './DeleteVmDialog.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Tabs from '#lib/shared/ui/Tabs.svelte';
	import Skeleton from '#lib/shared/ui/Skeleton.svelte';
	import VmDisksTab from './disks/VmDisksTab.svelte';
	import VmNetworkTab from './network/VmNetworkTab.svelte';
	import VmHardwareTab from './hardware/VmHardwareTab.svelte';

	import VmSnapshotsTab from './VmSnapshotsTab.svelte';
	import VmActivityTab from './VmActivityTab.svelte';
	import VmLoginCard from './VmLoginCard.svelte';
	import VmMetricsRow from './VmMetricsRow.svelte';
	import VmConnectTab from './VmConnectTab.svelte';
	import LeaseNotice from './LeaseNotice.svelte';
	import { leaseNeedsAttention } from './lease';
	import VmStateBanners from './VmStateBanners.svelte';
	import MachineStatusPill from './MachineStatusPill.svelte';
	import { displayStatus } from './display-status';
	import { compactBytes } from './machine-row';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getTaskOutcomeLedgerContext } from '#lib/features/tasks/task-outcome-ledger.svelte.js';
	import { getPowerActionsContext } from '#lib/features/tasks/power-actions.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { getChromeContext } from '#lib/features/chrome/chrome.svelte.js';
	import { announceEjectedIso } from '#lib/features/notifications/notifications.svelte.js';
	import { page } from '$app/state';
	import { beforeNavigate, goto } from '$app/navigation';
	import { currentUrl, writeUrl } from '#lib/shared/shallow-url.js';
	import { resolve } from '$app/paths';
	import Button from '#lib/shared/ui/Button.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import CinematicLine from '#lib/shared/ui/CinematicLine.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import OsMark from '#lib/shared/ui/OsMark.svelte';
	import MonitorIcon from '#lib/shared/ui/icons/MonitorIcon.svelte';
	import GaugeIcon from '#lib/shared/ui/icons/GaugeIcon.svelte';
	import DiscIcon from '#lib/shared/ui/icons/DiscIcon.svelte';
	import GlobeIcon from '#lib/shared/ui/icons/GlobeIcon.svelte';
	import CpuIcon from '#lib/shared/ui/icons/CpuIcon.svelte';
	import HistoryIcon from '#lib/shared/ui/icons/HistoryIcon.svelte';
	import ActivityIcon from '#lib/shared/ui/icons/ActivityIcon.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Textarea from '#lib/shared/ui/Textarea.svelte';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { guardDecision } from './unsaved-guard';

	const store = getVmDetailContext();
	const session = getSessionContext();
	const readOnly = $derived(session.role === 'auditor');
	// The sign-in cluster's Proxmox name reads better than its internal key.
	const clusterLabel = $derived(
		session.principal?.cluster === store.cluster && session.principal.clusterDisplayName ? session.principal.clusterDisplayName : store.cluster
	);

	interface Props {
		/** Optional back link at the top of the page. Only the admin detail
		 *  passes one (back to the admin machine collection); the owner view
		 *  already reaches the machine list through the sidebar. */
		backHref?: string;
		backLabel?: string;
	}

	let { backHref, backLabel }: Props = $props();

	const tray = getTaskTrayContext();
	const ledger = getTaskOutcomeLedgerContext();
	const powerActions = getPowerActionsContext();
	const toast = getToastContext();
	const chrome = getChromeContext();

	// Flat detail tabs (DESIGN.md §6.4): Overview answers "is it ready, and how
	// do I connect?"; the rest are one panel each. The active tab is local
	// state mirrored into the URL via writeUrl (shallow, no navigation):
	// deep links (?tab=) and reloads land on the right panel, and the switch
	// can never be swallowed by the unsaved-draft navigation guard.
	const PANEL_TABS = ['disks', 'network', 'hardware', 'snapshots'] as const;
	type PanelTab = (typeof PANEL_TABS)[number];
	type MainTab = 'overview' | PanelTab | 'activity';
	const tabs = [
		{ id: 'overview', label: () => m['vms.detail.tabOverview'](), icon: GaugeIcon },
		{ id: 'disks', label: () => m['vms.detail.tabDisks'](), icon: DiscIcon },
		{ id: 'network', label: () => m['vms.detail.tabNetwork'](), icon: GlobeIcon },
		{ id: 'hardware', label: () => m['vms.detail.tabHardware'](), icon: CpuIcon },
		{ id: 'snapshots', label: () => m['vms.detail.tabSnapshots'](), icon: HistoryIcon },
		{ id: 'activity', label: () => m['vm.activity.tab'](), icon: ActivityIcon }
	];

	function isPanelTab(id: string | null): id is PanelTab {
		return (PANEL_TABS as readonly string[]).includes(id ?? '');
	}

	function parseTab(searchParams: { get(name: string): string | null }): MainTab {
		const raw = searchParams.get('tab');
		// Legacy links: ?tab=configuration&sub=X pointed at a nested sub-tab and
		// ?tab=connect was the old default - both land on the flat equivalents.
		if (raw === 'configuration') {
			const sub = searchParams.get('sub');
			return isPanelTab(sub) ? sub : 'overview';
		}
		if (raw === 'activity' || isPanelTab(raw)) return raw;
		return 'overview';
	}

	let activeTab: MainTab = $derived(parseTab(currentUrl().searchParams));

	function selectTab(id: string): void {
		activeTab = id === 'activity' || isPanelTab(id) ? id : 'overview';
		// The default tab omits ?tab= to keep URLs clean; `sub` is a legacy
		// parameter that no longer selects anything.
		const url = new URL(currentUrl().href);
		if (activeTab === 'overview') url.searchParams.delete('tab');
		else url.searchParams.set('tab', activeTab);
		url.searchParams.delete('sub');
		writeUrl(url, { replace: true });
	}

	const status = $derived(
		store.entity === null
			? 'stopped'
			: displayStatus(
					{ cluster: store.cluster, vmid: store.vmid, status: store.entity.status },
					{ tray: { tasks: tray.tasks }, ledger, inFlightAction: store.inFlightActionKind }
				)
	);


	// Mirror this page's in-flight power action into the app-wide registry so
	// the Activity screen and the sidebar count see it too.
	$effect(() => {
		const kind = store.inFlightActionKind;
		const name = store.entity?.name ?? '';
		if (kind !== null) powerActions.begin({ cluster: store.cluster, vmid: store.vmid, name, action: kind });
		else powerActions.end(store.cluster, store.vmid);
	});
	$effect(() => () => powerActions.end(store.cluster, store.vmid));

	let confirmingShutdown = $state(false);

	async function power(kind: 'start' | 'shutdown'): Promise<void> {
		confirmingShutdown = false;
		const name = store.entity?.name ?? '';
		const ejected = await store.action(kind);
		if (ejected) announceEjectedIso(ejected, name, toast, chrome.notifications);
		if (store.actionError) {
			toast.error(m['toast.vmActionFailed']({ error: store.actionError }));
		} else {
			toast.success(kind === 'start' ? m['toast.vmStarted']({ name }) : m['toast.vmShutdown']({ name }));
		}
	}

	let deleteOpen = $state(false);
	let editingName = $state(false);
	let editingDescription = $state(false);
	let nameDraft = $state('');
	let descriptionDraft = $state('');
	let migrating = $state(false);
	let retrofitOpen = $state(false);

	function startEditName(): void {
		if (store.entity === null) return;
		nameDraft = store.entity.name;
		editingName = true;
	}

	async function commitName(): Promise<void> {
		if (!editingName) return;
		editingName = false;
		if (store.entity === null || nameDraft === store.entity.name) return;
		await store.patch(normalizeVmName(nameDraft), null);
	}

	function cancelName(): void {
		editingName = false;
		nameDraft = '';
	}

	function startEditDescription(): void {
		if (store.entity === null) return;
		descriptionDraft = store.entity.description ?? '';
		editingDescription = true;
	}

	async function commitDescription(): Promise<void> {
		if (!editingDescription) return;
		editingDescription = false;
		if (store.entity === null) return;
		await store.patch(null, descriptionDraft);
	}

	function cancelDescription(): void {
		editingDescription = false;
		descriptionDraft = '';
	}

	const draftDirty = $derived(
		store.entity !== null &&
			((editingName && nameDraft !== store.entity.name) ||
				(editingDescription && descriptionDraft !== (store.entity.description ?? '')))
	);
	/** Replays the navigation the guard cancelled, once the user discards. */
	let pendingNavigation: (() => void) | null = $state(null);

	beforeNavigate((navigation) => {
		const decision = guardDecision(navigation, draftDirty, page.url.pathname);
		if (decision === 'allow') return;
		navigation.cancel();
		if (decision === 'native') return;
		const delta = navigation.type === 'popstate' ? navigation.delta : 0;
		const target = navigation.to?.url;
		pendingNavigation = () => {
			if (delta !== 0) history.go(delta);
			else if (target) void goto(target);
		};
	});

	function discardAndLeave(): void {
		const replay = pendingNavigation;
		pendingNavigation = null;
		cancelName();
		cancelDescription();
		replay?.();
	}

	function handleNameKeydown(event: KeyboardEvent): void {
		if (event.key === 'Enter') {
			event.preventDefault();
			void commitName();
		} else if (event.key === 'Escape') {
			event.preventDefault();
			cancelName();
		}
	}
</script>

{#if store.loading && store.entity === null}
	<div role="status" aria-live="polite" class="grid gap-6" data-testid="vm-detail-skeleton">
		<CinematicLine mode="busy" />
		<div class="grid gap-2">
			<Skeleton class="h-10 w-56" />
			<Skeleton class="h-4 w-64" />
		</div>
		<Skeleton class="h-10 w-48" />
		<div class="grid grid-cols-2 gap-4 sm:grid-cols-4">
			<Skeleton class="h-20 w-full" />
			<Skeleton class="h-20 w-full" />
			<Skeleton class="h-20 w-full" />
			<Skeleton class="h-20 w-full" />
		</div>
		<div class="grid gap-2">
			<Skeleton class="h-10 w-full" />
			<Skeleton class="h-32 w-full" />
		</div>
	</div>
{:else if store.error}
	<Alert data-testid="vm-detail-error">{store.error}</Alert>
	<Button class="mt-4" variant="secondary" onclick={() => void store.load()} data-testid="vm-detail-retry">{m['common.retry']()}</Button>
{:else if store.entity}
	{const entity = $derived(store.entity)}
	<header class="mb-6 border-b border-border pb-6" data-testid="vm-detail-header">
		{#if backHref && backLabel}
			<ButtonLink href={backHref} variant="secondary" size="sm" class="mb-4" data-testid="page-back-link">
				{#snippet icon()}
					<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="h-3.5 w-3.5" aria-hidden="true">
						<path d="M12 5l-5 5 5 5" />
					</svg>
				{/snippet}
				{backLabel}
			</ButtonLink>
		{/if}
		<div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
			<div class="flex min-w-0 items-center gap-4">
				<span class="max-[369px]:hidden"><OsMark ostype={entity.ostype} size="lg" /></span>
				<div class="min-w-0">
					<h1 id="page-heading" tabindex="-1" class="flex flex-wrap items-center gap-2 text-2xl font-semibold tracking-tight focus:outline-none">
						{#if readOnly}
							<span data-testid="vm-name">{entity.name}</span>
						{:else if editingName}
							<input
								type="text"
								class="pv-input w-auto max-w-full text-2xl font-semibold tracking-tight"
								bind:value={nameDraft}
								onkeydown={handleNameKeydown}
								aria-label={m['vms.detail.clickToRename']()}
								aria-describedby={willLowercaseVmName(nameDraft) ? 'vm-name-lowercased' : undefined}
								data-testid="vm-name-edit"
							/>
							<Button size="sm" onclick={() => void commitName()} data-testid="vm-name-save">
								{m['common.save']()}
							</Button>
							<Button variant="secondary" size="sm" onclick={cancelName}>
								{m['common.cancel']()}
							</Button>
						{:else}
							<button
								type="button"
								class="group inline-flex items-center gap-1.5 truncate text-left hover:cursor-text hover:underline"
								onclick={startEditName}
								title={m['vms.detail.clickToRename']()}
								data-testid="vm-name"
							>
								{entity.name}
								<svg
									aria-hidden="true"
									class="size-4 shrink-0 text-muted-foreground opacity-60 transition-opacity group-hover:opacity-100"
									viewBox="0 0 20 20"
									fill="none"
									stroke="currentColor"
									stroke-width="1.5"
									stroke-linecap="round"
									stroke-linejoin="round"
								>
									<path d="M13.586 3.586a2 2 0 1 1 2.828 2.828l-8.486 8.486a2 2 0 0 1-.878.508l-3.25.867.867-3.25a2 2 0 0 1 .508-.878l8.485-8.487Z" />
								</svg>
							</button>
						{/if}
					</h1>
					{#if editingName && willLowercaseVmName(nameDraft)}
						<p id="vm-name-lowercased" role="status" class="mt-1 text-xs font-medium text-warning-soft-foreground">{m['vms.nameLowercased']({ name: normalizeVmName(nameDraft) })}</p>
					{/if}
					<p class="mt-1 text-sm text-muted-foreground">
						{m['vms.detail.identityLine']({ cpu: entity.cpuCores, memory: compactBytes(entity.memoryTotal), disk: compactBytes(entity.diskTotal) })}
						· <span class="font-mono">VM {entity.vmid}</span>
						<span class="text-muted-foreground-subtle" data-testid="vm-placement">· <span class="font-mono">{clusterLabel}{#if session.isAdmin} / {entity.node}{/if}</span></span>
					</p>
					{#if session.isAdmin}
						<p class="mt-0.5 font-mono text-xs text-muted-foreground-subtle" data-testid="vm-meta">
							{m['vms.detail.meta']({ vmid: String(entity.vmid), node: entity.node, pool: entity.pool })}
						</p>
					{/if}
				</div>
			</div>
			<div class="flex flex-wrap items-center gap-2">
				<span aria-live="polite" data-testid="vm-status" data-status={status}>
					<MachineStatusPill {status} size="md" pending={store.actionInFlight} />
				</span>
				{#if entity.lock}
					<span data-testid="vm-lock-badge">
						<Pill tone="warn" size="md" dot={false} label={m['vms.lock.badge']({ lock: entity.lock })} />
					</span>
				{/if}
				{#if !readOnly}
					{#if entity.status === 'running'}
						<ButtonLink href={resolve('/vms/[cluster]/[vmid]/console', { cluster: store.cluster, vmid: String(store.vmid) })} variant="primary" data-testid="vm-console-open">
							{#snippet icon()}<MonitorIcon class="h-4 w-4" />{/snippet}
							{m['vms.detail.connect.consoleOpen']()}
						</ButtonLink>
					{:else}
						<span title={m['vms.detail.consoleNeedsRunning']()}>
							<Button variant="primary" disabled aria-describedby="vm-console-hint" data-testid="vm-console-disabled">
								<MonitorIcon class="h-4 w-4" />
								{m['vms.detail.connect.consoleOpen']()}
							</Button>
							<span id="vm-console-hint" class="sr-only">{m['vms.detail.consoleNeedsRunning']()}</span>
						</span>
					{/if}
					{#if entity.status === 'running'}
						<Button
							variant="secondary"
							loading={store.actionInFlight && store.inFlightActionKind === 'shutdown'}
							disabled={store.actionInFlight}
							onclick={() => (confirmingShutdown = true)}
							data-testid="vm-power-shutdown"
						>
							{m['vms.detail.power.shutdown']()}
						</Button>
					{:else if entity.status === 'stopped'}
						<Button
							loading={store.actionInFlight && store.inFlightActionKind === 'start'}
							disabled={store.actionInFlight || status === 'provisioning'}
							onclick={() => void power('start')}
							data-testid="vm-power-start"
						>
							{m['vms.detail.power.start']()}
						</Button>
					{/if}
					<VmActionBar
						hideDelete={session.restricted}
						onDelete={() => { deleteOpen = true; }}
						onMigrate={session.isAdmin ? () => { migrating = true; } : undefined}
						onRetrofit={session.isAdmin ? () => { retrofitOpen = true; } : undefined}
					/>
				{/if}
			</div>
		</div>

		{#if entity.lock && session.isAdmin && !session.restricted}
			<p class="mt-2 font-mono text-xs text-muted-foreground" data-testid="vm-lock-unlock-command">
				{m['vms.lock.unlockCommand']({ vmid: String(entity.vmid) })}
			</p>
		{/if}
	</header>

	<div class="mb-4 grid gap-3 empty:hidden">
		<VmStateBanners
			{status}
			{confirmingShutdown}
			onConfirmShutdown={() => void power('shutdown')}
			onCancelShutdown={() => (confirmingShutdown = false)}
		/>
		{#if leaseNeedsAttention(entity.lease)}
			<Alert tone="warning" role="status" pad="lg" data-testid="vm-lease-banner">
				<LeaseNotice machine={entity} lease={entity.lease} detailed canExtend={!session.restricted} onExtended={(lease) => store.applyLease(lease)} />
			</Alert>
		{/if}
		{#if store.actionError}
			<Alert data-testid="vm-action-error">{store.actionError}</Alert>
		{/if}
		{#if store.retrofitError}
			<Alert data-testid="vm-retrofit-seabios-error">{store.retrofitError}</Alert>
		{/if}
	</div>
	{#if store.actionInFlight && store.entity}
		<p role="status" aria-live="polite" class="sr-only" data-testid="vm-action-aria">
			{m['vms.detail.statusChanged']({ name: store.entity.name, status: store.entity.status })}
		</p>
	{/if}

	<Tabs {tabs} look="folder" bind:active={() => activeTab, selectTab} />

	<div id="panel-overview" role="tabpanel" aria-labelledby="tab-overview" hidden={activeTab !== 'overview'} class="pv-tabpanel">
		<div class="grid grid-cols-1 content-start gap-5 lg:grid-cols-[minmax(0,1fr)_300px]">
			<div class="grid grid-cols-1 content-start gap-5">
				<VmConnectTab {status} onStart={readOnly ? undefined : () => void power('start')} />
				{#if !readOnly && !session.restricted}<VmLoginCard />{/if}
				<VmMetricsRow onHardware={readOnly ? undefined : () => selectTab('hardware')} />
			</div>

			<Card as="aside" pad="lg" aria-labelledby="vm-details-heading" class="self-start">
				<h2 id="vm-details-heading" class="eyebrow text-muted-foreground-subtle">
					{m['vms.detail.detailsHeading']()}
				</h2>
				<dl class="mt-4 grid gap-y-3 text-sm" data-testid="vm-details">
					<div class="flex items-baseline justify-between gap-4">
						<dt class="text-xs text-muted-foreground">{m['vms.detail.config.size']()}</dt>
						<dd>{m['vms.detail.config.sizeValue']({ cpu: entity.cpuCores, memory: compactBytes(entity.memoryTotal) })}</dd>
					</div>
					<div class="flex items-baseline justify-between gap-4">
						<dt class="text-xs text-muted-foreground">{m['vms.detail.config.disk']()}</dt>
						<dd class="font-mono">{compactBytes(entity.diskTotal)}</dd>
					</div>
					<div class="flex items-baseline justify-between gap-4">
						<dt class="text-xs text-muted-foreground">{m['vms.detail.fieldVmid']()}</dt>
						<dd class="font-mono">{entity.vmid}</dd>
					</div>
					<div class="flex items-baseline justify-between gap-4">
						<dt class="text-xs text-muted-foreground">{m['common.cluster']()}</dt>
						<dd class="font-mono">{clusterLabel}</dd>
					</div>
					{#if session.isAdmin}
						<div class="flex items-baseline justify-between gap-4">
							<dt class="text-xs text-muted-foreground">{m['common.node']()}</dt>
							<dd class="font-mono">{entity.node}</dd>
						</div>
						<div class="flex items-baseline justify-between gap-4">
							<dt class="text-xs text-muted-foreground">{m['vms.list.columnPool']()}</dt>
							<dd class="font-mono">{entity.pool}</dd>
						</div>
					{/if}
					{#if entity.lease}
						{const warned = $derived(leaseNeedsAttention(entity.lease))}
						<div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-2" data-testid="vm-lease">
							<dt class="text-xs text-muted-foreground">{m['vms.detail.fieldLease']()}</dt>
							<dd class="flex flex-wrap items-center gap-2">
								<span class={warned ? 'font-medium text-warning-soft-foreground' : ''}>{formatDate(entity.lease.expiresAt)}</span>
								<!-- The notice above the tabs has the button once the lease needs attention. -->
								{#if !session.restricted && !warned}
									<Button variant="secondary" size="sm" onclick={() => void store.extendLease()} label={m['vms.lease.extend']()} disabled={store.leaseInFlight}>
										{m['vms.lease.extend']()}
									</Button>
								{/if}
							</dd>
						</div>
						{#if store.leaseError}
							<p role="alert" class="text-sm text-destructive">{store.leaseError}</p>
						{/if}
					{/if}
				</dl>

				<div class="mt-6 border-t border-border pt-5">
					<div class="flex items-center justify-between">
						<h2 class="eyebrow text-muted-foreground-subtle">{m['vms.detail.descriptionLabel']()}</h2>
						{#if !readOnly && !editingDescription}
							<Button variant="secondary" size="sm" onclick={startEditDescription} label={m['common.edit']()}>
								{m['common.edit']()}
							</Button>
						{/if}
					</div>
					{#if editingDescription}
						<Textarea
							class="mt-3"
							bind:value={descriptionDraft}
							onEscape={cancelDescription}
							onCmdEnter={() => void commitDescription()}
							data-testid="vm-description-edit"
							focusOnMount
						/>
						<div class="mt-3 flex gap-2">
							<Button size="sm" onclick={() => void commitDescription()} data-testid="vm-description-save">
								{m['common.save']()}
							</Button>
							<Button variant="secondary" size="sm" onclick={cancelDescription}>
								{m['common.cancel']()}
							</Button>
						</div>
					{:else if entity.descriptionHtml}
						<div class="mt-3 w-full text-left text-sm leading-6" data-testid="vm-description">
							<article class="prose prose-sm max-w-none dark:prose-invert">
								<!-- eslint-disable-next-line svelte/no-at-html-tags -- backend renderer is XSS-safe (server/internal/httpapi/markdown.go) -->
								{@html entity.descriptionHtml}
							</article>
						</div>
					{:else if readOnly}
						<p class="mt-3 text-sm text-muted-foreground">{m['vms.detail.noDescription']()}</p>
					{:else}
						<button
							type="button"
							class="mt-3 text-sm text-muted-foreground underline-offset-2 hover:cursor-text hover:text-foreground hover:underline"
							onclick={startEditDescription}
							title={m['vms.detail.clickToEdit']()}
							data-testid="vm-description"
						>
							{m['vms.detail.noDescription']()}
						</button>
					{/if}
				</div>
			</Card>
		</div>
	</div>

	<div id="panel-disks" role="tabpanel" aria-labelledby="tab-disks" hidden={activeTab !== 'disks'} class="pv-tabpanel">
		<VmDisksTab {readOnly} />
	</div>

	<div id="panel-network" role="tabpanel" aria-labelledby="tab-network" hidden={activeTab !== 'network'} class="pv-tabpanel">
		<VmNetworkTab {readOnly} />
	</div>

	<div id="panel-hardware" role="tabpanel" aria-labelledby="tab-hardware" hidden={activeTab !== 'hardware'} class="pv-tabpanel">
		<VmHardwareTab {readOnly} />
	</div>

	<div id="panel-snapshots" role="tabpanel" aria-labelledby="tab-snapshots" hidden={activeTab !== 'snapshots'} class="pv-tabpanel">
		{#if activeTab === 'snapshots'}
			<VmSnapshotsTab {readOnly} />
		{/if}
	</div>

	<div id="panel-activity" role="tabpanel" aria-labelledby="tab-activity" hidden={activeTab !== 'activity'} class="pv-tabpanel">
		{#if activeTab === 'activity'}
			<VmActivityTab />
		{/if}
	</div>

	{#if store.patchError}
		<Alert data-testid="vm-patch-error" class="pv-tabpanel">{store.patchError}</Alert>
	{/if}

	{#if migrating}
		<MigrateDialog cluster={store.cluster} vmid={store.vmid} name={entity.name} onClose={() => (migrating = false)} />
	{/if}
	{#if !session.restricted}
		<DeleteVmDialog bind:open={deleteOpen} />
	{/if}

	<ConfirmDialog
		open={retrofitOpen}
		title={m['vms.detail.retrofitSeabiosConfirmTitle']({ name: store.entity?.name ?? '' })}
		message={m['vms.detail.retrofitSeabiosConfirmMessage']()}
		confirmLabel={m['vms.detail.retrofitSeabiosConfirm']()}
		cancelLabel={m['common.cancel']()}
		confirming={store.retrofitInFlight}
		testId="vm-retrofit-seabios-confirm"
		onConfirm={async () => { await store.retrofitSeaBIOS(true); if (!store.retrofitError) retrofitOpen = false; }}
		onClose={() => { retrofitOpen = false; }}
	/>

	<ConfirmDialog
		open={pendingNavigation !== null}
		title={m['vms.detail.discardDraftTitle']()}
		message={m['vms.detail.discardDraftMessage']()}
		confirmLabel={m['vms.detail.discardDraftConfirm']()}
		cancelLabel={m['vms.detail.discardDraftKeep']()}
		testId="vm-discard-draft-confirm"
		onConfirm={discardAndLeave}
		onClose={() => { pendingNavigation = null; }}
	/>
{/if}
