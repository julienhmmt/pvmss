<script lang="ts">
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { getDashboardContext, type NodeSummary } from './dashboard.svelte';
	import { groupNodesByCluster } from './dashboard-nodes';
	import { hasActionableAlerts, usageTone, withQuery } from './dashboard-alerts';
	import DashboardAttention from './DashboardAttention.svelte';
	import DashboardOnboarding from './DashboardOnboarding.svelte';
	import DashboardBusyVMs from './DashboardBusyVMs.svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import UserIcon from '#lib/shared/ui/icons/UserIcon.svelte';
	import FeatureQuotasIcon from '#lib/shared/ui/icons/FeatureQuotasIcon.svelte';
	import FeatureMultiClusterIcon from '#lib/shared/ui/icons/FeatureMultiClusterIcon.svelte';
	import MonitorIcon from '#lib/shared/ui/icons/MonitorIcon.svelte';
	import HistoryIcon from '#lib/shared/ui/icons/HistoryIcon.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Skeleton from '#lib/shared/ui/Skeleton.svelte';
	import EmptyState from '#lib/shared/ui/EmptyState.svelte';
	import { formatBytes, usagePercent } from '#lib/shared/format-bytes.js';
	import { m } from '#lib/paraglide/messages.js';
	import { formatDateTime, formatTime } from '#lib/shared/format-date.js';
	import { activityMessage, auditTarget } from '#lib/features/activity/activity.svelte.js';
	import { post } from '#lib/shared/api/client.js';

	const session = getSessionContext();
	const auditor = $derived(session?.role === 'auditor');


	const store = getDashboardContext();

	async function handleClusterRetry(): Promise<void> {
		try {
			if (!auditor) await post('/api/v1/cluster/refresh');
		} catch {
			// The refresh may fail (cluster still down) - reload picks up the
			// current state either way.
		}
		await store.load();
	}

	const TONE_BG = { success: 'bg-success', warning: 'bg-warning', destructive: 'bg-destructive' } as const;

	function cpuPercent(node: NodeSummary): number {
		return Math.min(100, Math.round(node.cpuUsage * 100));
	}

	function goToNodeDetails(node: NodeSummary): void {
		void goto(`${resolve('/admin/nodes/[cluster]/[node]', { cluster: node.clusterKey, node: node.name })}?from=dashboard`);
	}

	// Badge text and tone per node state; undefined state (catalog unreadable) gets none.
	function nodeBadge(node: NodeSummary): { label: string; tone: string } | null {
		switch (node.state) {
			case 'offline':
				return { label: m['admin.dashboard.nodeState.offline'](), tone: 'bg-destructive-soft text-destructive-soft-foreground' };
			case 'incomplete':
				return { label: m['admin.dashboard.nodeState.incomplete'](), tone: 'bg-warning-soft text-warning-soft-foreground' };
			case 'disabled_with_vms':
				return { label: m['admin.dashboard.nodeState.disabled_with_vms']({ count: node.pvmssVMCount }), tone: 'bg-warning-soft text-warning-soft-foreground' };
			case 'ready':
				return node.vmCount === 0
					? { label: m['admin.dashboard.nodeNoVMs'](), tone: 'bg-muted text-muted-foreground' }
					: { label: m['admin.dashboard.nodeState.ready'](), tone: 'bg-success-soft text-success-soft-foreground' };
			default:
				return null;
		}
	}

	const MISSING_LABEL: Record<string, () => string> = {
		storage: () => m['admin.dashboard.missing.storage'](),
		bridge: () => m['admin.dashboard.missing.bridge'](),
		iso_or_template: () => m['admin.dashboard.missing.iso_or_template']()
	};

	function missingText(missing: readonly string[]): string {
		return m['admin.dashboard.nodeMissing']({ items: missing.map((code) => MISSING_LABEL[code]?.() ?? code).join(', ') });
	}

	const nodeGroups = $derived(groupNodesByCluster(store.summary?.nodes ?? []));

	// Opens the pools page with its create dialog already up.
	const createUserHref = `${resolve('/admin/pools')}?create=1`;

	// The dashboard is a glance: the busiest storages and the latest changes,
	// each card linking to its full page.
	const STORAGE_LIMIT = 5;
	const RECENT_LIMIT = 5;

	// Pending quota requests ride in the alerts, one row per cluster.
	const pendingQuotaCount = $derived(
		(store.summary?.alerts ?? [])
			.filter((alert) => alert.kind === 'quota_requests_pending')
			.reduce((total, alert) => total + (alert.used ?? 0), 0)
	);

	const unreachableClusters = $derived((store.summary?.alerts ?? []).filter((alert) => alert.kind === 'cluster_unreachable').length);

	// Auditors are read-only, so they get no "create" shortcut. `alert` tints a card that needs attention.
	const quickActions = $derived([
		...(auditor
			? []
			: [{ testid: 'dashboard-create-user', href: createUserHref, icon: UserIcon, label: m['admin.dashboard.createUser'](), hint: m['admin.dashboard.createUserHint'](), primary: true, alert: false }]),
		{
			testid: 'dashboard-quota-requests',
			href: resolve('/admin/quota-requests'),
			icon: FeatureQuotasIcon,
			label: m['admin.quotaRequests.title'](),
			hint: pendingQuotaCount > 0 ? m['admin.dashboard.quotaRequestsPending']({ count: pendingQuotaCount }) : m['admin.dashboard.quotaRequestsHint'](),
			primary: false,
			alert: pendingQuotaCount > 0
		},
		{
			testid: 'dashboard-clusters',
			href: resolve('/admin/clusters'),
			icon: FeatureMultiClusterIcon,
			label: m['admin.dashboard.quickClusters'](),
			hint: unreachableClusters > 0 ? m['admin.dashboard.quickClustersDown']({ count: unreachableClusters }) : m['admin.dashboard.quickClustersHint'](),
			primary: false,
			alert: unreachableClusters > 0
		},
		{ testid: 'dashboard-machines', href: resolve('/admin/vms'), icon: MonitorIcon, label: m['admin.dashboard.quickMachines'](), hint: m['admin.dashboard.quickMachinesHint'](), primary: false, alert: false },
		{ testid: 'dashboard-audit', href: resolve('/admin/settings'), icon: HistoryIcon, label: m['admin.dashboard.quickAudit'](), hint: m['admin.dashboard.quickAuditHint'](), primary: false, alert: false }
	]);

	// Two clusters can both have a "local" on "pve-node-01": name the cluster then.
	const storagesSpanClusters = $derived(new Set((store.summary?.storages ?? []).map((s) => s.cluster)).size > 1);
	const busiestStorages = $derived([...(store.summary?.storages ?? [])].sort((a, b) => b.percent - a.percent).slice(0, STORAGE_LIMIT));

	// Shown in clear, not behind a hover: an admin reads the split at a glance.
	const VM_STATUS_BREAKDOWN = [
		{ key: 'running', dot: 'bg-success', label: () => m['machine.status.running']() },
		{ key: 'paused', dot: 'bg-warning', label: () => m['machine.status.paused']() },
		{ key: 'stopped', dot: 'bg-muted-foreground', label: () => m['machine.status.stopped']() },
		{ key: 'other', dot: 'bg-info', label: () => m['admin.dashboard.vmOther']() }
	] as const;
</script>

{#snippet bar(pct: number)}
	<div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
		<div class="h-full origin-left rounded-full {TONE_BG[usageTone(pct)]} transition-transform duration-500 motion-reduce:transition-none" style:transform="scaleX({pct / 100})"></div>
	</div>
{/snippet}

<PageHeader title={m['admin.dashboard.title']()}>
	{#snippet actions()}
		<div class="flex items-center gap-3">
			{#if store.summary}
				<p class="text-xs text-muted-foreground" data-testid="dashboard-refreshed-at">
					{m['admin.dashboard.refreshed']()} <time datetime={store.summary.refreshedAt}>{formatTime(store.summary.refreshedAt)}</time>
				</p>
			{/if}
			<Button variant="secondary" size="sm" loading={store.loading} onclick={() => void store.load()}>
				{m['common.refresh']()}
			</Button>
		</div>
	{/snippet}
</PageHeader>

<section class="mb-6" aria-labelledby="dashboard-quick-actions">
	<h2 id="dashboard-quick-actions" class="mb-3 text-sm font-semibold text-foreground">{m['admin.dashboard.quickActions']()}</h2>
	<!-- 1 column on phones, 2 on tablets (an odd last card spans both), 5 once the content area is wide enough. -->
	<div class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-5">
		{#each quickActions as action (action.testid)}
			<a
				href={action.href}
				class="flex min-h-20 items-center gap-3 rounded-xl border bg-card p-4 transition-colors duration-150 hover:shadow-raised pv-focus sm:max-xl:[&:last-child:nth-child(odd)]:col-span-2 {action.primary ? 'border-primary/40 hover:border-primary/70' : 'border-border hover:border-muted-foreground-subtle'}"
				data-testid={action.testid}
			>
				<span class="grid h-10 w-10 shrink-0 place-items-center rounded-lg {action.primary ? 'bg-primary-solid text-primary-foreground' : action.alert ? 'bg-warning-soft text-warning-soft-foreground' : 'bg-muted text-muted-foreground'}">
					<action.icon class="h-5 w-5" />
				</span>
				<span class="flex min-w-0 flex-col">
					<span class="truncate text-sm font-semibold text-foreground">{action.label}</span>
					<span class="line-clamp-2 text-xs {action.alert ? 'font-medium text-foreground' : 'text-muted-foreground'}">{action.hint}</span>
				</span>
			</a>
		{/each}
	</div>
</section>

{#if store.loading}
	<div role="status" aria-live="polite" class="sr-only">{m['common.loading']()}</div>
	<div class="grid gap-4" data-testid="dashboard-stats-skeleton">
		<Skeleton class="h-24 w-full" />
		<Skeleton class="h-16 w-full" />
	</div>
	<div class="mt-6 grid grid-cols-1 gap-4 md:grid-cols-2" data-testid="dashboard-nodes-skeleton">
		<Skeleton class="h-40 w-full" />
		<Skeleton class="h-40 w-full" />
	</div>
{:else if store.errorCode === 'inventory_not_ready'}
	<EmptyState
		title={m['admin.dashboard.clusterUnreachableTitle']()}
		description={m['admin.dashboard.clusterUnreachableDescription']()}
		tone="error"
		dataTestid="dashboard-cluster-unreachable"
	>
		{#snippet actions()}
			<Button onclick={() => void handleClusterRetry()} data-testid="dashboard-cluster-retry">
				{m['admin.dashboard.clusterUnreachableRetry']()}
			</Button>
		{/snippet}
	</EmptyState>
{:else if store.error}
	<Alert>{store.error}</Alert>
{:else if store.summary}
	{const summary = $derived(store.summary)}
	<div role="status" aria-live="polite" class="sr-only">{m['admin.dashboard.loaded']()}</div>

	<section class="space-y-6">
		{#if !auditor && summary.onboarding}
			<DashboardOnboarding steps={summary.onboarding.steps} onMarkDone={(keys) => store.completeOnboarding(keys)} />
		{/if}
		{#if hasActionableAlerts(summary.alerts)}
			<DashboardAttention alerts={summary.alerts} />
		{/if}

		<Card pad="none">
			<div class="flex flex-wrap items-center gap-x-6 gap-y-3 px-5 py-4 text-sm" data-testid="dashboard-vm-status">
				<p class="font-semibold text-foreground">
					{m['admin.dashboard.vmStatusTitle']()}
					<span class="ml-1 font-normal text-muted-foreground" data-testid="dashboard-vm-total">
						{m['admin.dashboard.vmTotal']({ count: summary.pvmssVMCount })}
					</span>
				</p>
				<ul class="flex flex-wrap items-center gap-x-5 gap-y-1">
					{#each VM_STATUS_BREAKDOWN as row (row.key)}
						<li class="flex items-center gap-2" data-testid="dashboard-vm-status-{row.key}">
							<span class="h-2 w-2 shrink-0 rounded-full {row.dot}" aria-hidden="true"></span>
							<span class="text-muted-foreground">{row.label()}</span>
							<span class="font-mono font-semibold tabular-nums">{summary.pvmssVMStatusCounts[row.key]}</span>
						</li>
					{/each}
				</ul>
				<div class="flex flex-wrap items-center gap-x-2 gap-y-1 lg:ml-auto" data-testid="dashboard-vm-other-count">
					<p class="font-semibold text-foreground">{m['admin.dashboard.vmOtherTitle']()}</p>
					<span class="font-mono font-semibold tabular-nums">{summary.otherVMCount}</span>
					<span class="text-muted-foreground">{m['admin.dashboard.vmOtherDescription']()}</span>
				</div>
				<a href={resolve('/admin/vms')} class="text-xs font-medium text-primary hover:underline pv-focus" data-testid="dashboard-vm-all">
					{m['admin.dashboard.vmAll']()}
				</a>
			</div>
			<DashboardBusyVMs topCPU={summary.topCPU} topMemory={summary.topMemory} />
		</Card>

		{#if summary.catalogUnavailable}
			<Alert tone="warning" role="status" data-testid="dashboard-catalog-unavailable">{m['admin.dashboard.catalogUnavailable']()}</Alert>
		{/if}

		{#if summary.nodes.length === 0}
			<EmptyState title={m['admin.dashboard.emptyTitle']()} description={m['admin.dashboard.emptyBody']()} dataTestid="dashboard-empty">
				{#snippet actions()}
					{#if !auditor}<ButtonLink href={createUserHref}>{m['admin.dashboard.createUser']()}</ButtonLink>{/if}
				{/snippet}
			</EmptyState>
		{:else}
			<div class="space-y-3">
				<h2 class="text-sm font-semibold text-foreground">{m['admin.dashboard.nodesHeader']()}</h2>
				{#each nodeGroups as group (group.clusterKey)}
				{#if nodeGroups.length > 1}
					<p class="flex items-baseline gap-2 text-xs" data-testid="dashboard-node-group">
						<span class="font-semibold text-foreground">{group.label}</span>
						<span class="text-muted-foreground tabular-nums">{m['admin.dashboard.clusterGroupCounts']({ nodes: group.nodes.length, vms: group.vmCount })}</span>
					</p>
				{/if}
				<div class="grid grid-cols-1 gap-4 md:grid-cols-2 2xl:grid-cols-3" data-testid="dashboard-nodes-grid">
					{#each group.nodes as node (`${node.cluster}/${node.name}`)}
						{const cpuPct = $derived(cpuPercent(node))}
						{const memPct = $derived(usagePercent(node.memoryUsedBytes, node.memoryTotalBytes))}
						{const badge = $derived(nodeBadge(node))}
						<button
							type="button"
							class="flex flex-col gap-4 rounded-xl border border-border bg-card p-4 text-left shadow-card transition-[box-shadow,border-color] duration-150 hover:border-muted-foreground-subtle hover:shadow-raised pv-focus"
							onclick={() => goToNodeDetails(node)}
							data-testid="dashboard-node-card"
							data-node={node.name}
						>
							<div class="flex items-start justify-between gap-3">
								<div class="flex min-w-0 items-start gap-2">
									<span class="mt-1.5 h-2 w-2 shrink-0 rounded-full {node.status === 'online' ? 'bg-success' : 'bg-destructive'}" aria-hidden="true"></span>
									<span class="flex min-w-0 flex-col">
										<span class="truncate font-mono text-sm font-semibold">{node.name}</span>
										<span class="truncate text-xs text-muted-foreground">{node.cluster}</span>
									</span>
								</div>
								<span class="shrink-0 text-xs text-muted-foreground tabular-nums">
									{m['admin.dashboard.nodeVmsRunning']({ running: node.vmRunningCount, total: node.vmCount })}
								</span>
							</div>
							{#if badge || (node.missing?.length ?? 0) > 0 || node.unadoptedVMCount > 0}
								<div class="flex flex-wrap items-center gap-2 text-xs">
									{#if badge}
										<span class="rounded-full px-2 py-0.5 font-medium {badge.tone}" data-testid="dashboard-node-state">{badge.label}</span>
									{/if}
									{#if node.missing?.length}
										<span class="text-muted-foreground">{missingText(node.missing)}</span>
									{/if}
									{#if node.unadoptedVMCount > 0}
										<span class="rounded-full bg-warning-soft px-2 py-0.5 font-medium text-warning-soft-foreground" data-testid="dashboard-node-unadopted">{m['admin.dashboard.nodeUnadopted']({ count: node.unadoptedVMCount })}</span>
									{/if}
								</div>
							{/if}
							{#if node.status === 'online'}
							<div class="grid gap-3">
								{#each [{ label: `${m['admin.dashboard.cpu']()} · ${node.cpuCores} ${m['common.coreCount']({ count: node.cpuCores })}`, value: `${cpuPct}%`, pct: cpuPct }, { label: m['admin.dashboard.memory'](), value: `${formatBytes(node.memoryUsedBytes)} / ${formatBytes(node.memoryTotalBytes)}`, pct: memPct }] as meter (meter.label)}
									<div class="flex flex-col gap-1.5">
										<div class="flex items-center justify-between gap-3 text-xs text-muted-foreground">
											<span class="truncate">{meter.label}</span>
											<span class="shrink-0 font-mono tabular-nums">{meter.value}</span>
										</div>
										{@render bar(meter.pct)}
									</div>
								{/each}
							</div>
							{:else}
								<p class="text-xs text-muted-foreground" data-testid="dashboard-node-capacity-unknown">{m['admin.dashboard.capacityUnknown']()}</p>
							{/if}
							<div class="grid gap-0.5 text-xs text-muted-foreground tabular-nums" data-testid="dashboard-node-share">
								<span>{m['admin.dashboard.nodePvmssShare']({ count: node.pvmssVMCount, ram: node.pvmssRamGB })}</span>
								{#if node.policyMaxVMs > 0}
									<span>{m['admin.dashboard.nodePolicyVMs']({ used: node.pvmssVMCount, max: node.policyMaxVMs })}</span>
								{/if}
								{#if node.policyMaxRamGB > 0}
									<span>{m['admin.dashboard.nodePolicyRAM']({ used: node.pvmssRamGB, max: node.policyMaxRamGB })}</span>
								{/if}
							</div>
						</button>
					{/each}
				</div>
				{/each}
				{#if summary.otherNodeCount > 0}
					<a href={resolve('/admin/nodes')} class="inline-block text-xs text-muted-foreground hover:text-foreground hover:underline pv-focus" data-testid="dashboard-other-nodes">
						{m['admin.dashboard.otherNodes']({ count: summary.otherNodeCount })}
					</a>
				{/if}
			</div>
		{/if}

		<div class="grid grid-cols-1 gap-6 items-start xl:grid-cols-2">
			<Card pad="none" title={m['admin.dashboard.storageTitle']()}>
				{#snippet actions()}
					<a href={resolve('/admin/storages')} class="text-xs font-medium text-primary hover:underline pv-focus">
						{m['admin.dashboard.storageAll']({ count: summary.storages.length })}
					</a>
				{/snippet}
				{#if summary.storages.length === 0}
					<p class="px-5 py-4 text-sm text-muted-foreground">{m['admin.dashboard.storageEmpty']()}</p>
				{:else}
					<ul class="divide-y divide-border" data-testid="dashboard-storages">
						{#each busiestStorages as storage (`${storage.cluster}/${storage.node ?? ''}/${storage.name}`)}
							<li class="grid gap-1.5 px-5 py-3" data-testid="dashboard-storage" data-shared={storage.shared}>
								<div class="flex items-baseline justify-between gap-3 text-sm">
									<span class="min-w-0 truncate">
										<span class="font-mono font-semibold">{storage.name}</span>
										<span class="ml-2 text-xs text-muted-foreground">{storage.shared ? m['admin.dashboard.storageShared']() : storage.node}{#if storagesSpanClusters}&nbsp;· <a class="hover:text-foreground hover:underline pv-focus" href={withQuery(resolve('/admin/clusters/[name]', { name: storage.cluster }), { tab: 'infrastructure' })}>{storage.cluster}</a>{/if}</span>
									</span>
									<span class="shrink-0 text-xs text-muted-foreground tabular-nums">
										<span class="hidden sm:inline">{m['admin.dashboard.storageFree']({ free: formatBytes(Math.max(0, storage.totalBytes - storage.usedBytes)), total: formatBytes(storage.totalBytes) })}</span>
										<span class="ml-2 font-mono font-semibold text-foreground">{storage.percent}%</span>
									</span>
								</div>
								{@render bar(Math.min(100, storage.percent))}
							</li>
						{/each}
					</ul>
				{/if}
			</Card>

			<Card pad="none" title={m['admin.dashboard.recentTitle']()}>
				{#snippet actions()}
					<a href={resolve('/admin/settings')} class="text-xs font-medium text-primary hover:underline pv-focus">
						{m['admin.dashboard.recentAll']()}
					</a>
				{/snippet}
				{#if summary.recentChanges.length === 0}
					<p class="px-5 py-4 text-sm text-muted-foreground">{m['admin.dashboard.recentEmpty']()}</p>
				{:else}
					<ul class="divide-y divide-border" data-testid="dashboard-recent-changes">
						{#each summary.recentChanges.slice(0, RECENT_LIMIT) as change (change.id)}
							<li class="flex items-baseline gap-3 px-5 py-2.5 text-sm">
								<time class="w-36 shrink-0 whitespace-nowrap font-mono text-xs text-muted-foreground tabular-nums" datetime={change.timestamp}>
									{formatDateTime(change.timestamp, 'short')}
								</time>
								<span class="min-w-0 truncate text-xs font-semibold" title={activityMessage(change.action)}>{activityMessage(change.action)}</span>
								<span class="min-w-0 flex-1 truncate text-muted-foreground">
									{change.actor}{#if change.vmid !== null}&nbsp;· VM {change.vmid}{:else if change.targetType}&nbsp;· {auditTarget(change.targetType, change.targetId)}{/if}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
			</Card>
		</div>
	</section>
{/if}
