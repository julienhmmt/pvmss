<script lang="ts">
	import ResourceQuota from '#lib/shared/ui/ResourceQuota.svelte';
	/**
	 * The pool user's dashboard (/dashboard): quick actions, fleet health and
	 * allowance at a glance. Zero machines hands the page to FirstRunCard -
	 * the same onboarding the machine list uses. Pinned machines (a
	 * per-browser convenience) get their own row when they exist.
	 */
	import { resolve } from '$app/paths';
	import { UserDashboardStore, countByStatus, expiringMachines, groupFleet, pinnedMachines } from './dashboard.svelte.js';
	import { readPins } from '#lib/features/chrome/pinned-vms.js';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import LeaseNotice from '#lib/features/vms/LeaseNotice.svelte';
	import FirstRunCard from '#lib/features/vms/FirstRunCard.svelte';
	import QuotaRequestPanel from '#lib/features/quota-requests/QuotaRequestPanel.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Skeleton from '#lib/shared/ui/Skeleton.svelte';
	import AllowanceMeter from '#lib/shared/ui/AllowanceMeter.svelte';
	import MonitorIcon from '#lib/shared/ui/icons/MonitorIcon.svelte';
	import FeatureQuotasIcon from '#lib/shared/ui/icons/FeatureQuotasIcon.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import type { VmListItem } from '#lib/features/vms/list.svelte.js';

	interface Props {
		store: UserDashboardStore;
	}

	let { store }: Props = $props();

	const session = getSessionContext();

	/** Mirrors FirstRunCard/MachineList: beyond this the meter is unreadable. */
	const MAX_SEGMENTS = 20;

	const counts = $derived(countByStatus(store.items));
	const fleet = $derived(groupFleet(store.items));
	const expiring = $derived(expiringMachines(store.items));
	const allOff = $derived(fleet.started.length === 0 && fleet.stopped.length > 0);
	const pins = $derived(readPins(session.principal?.username ?? ''));
	const pinned = $derived(pinnedMachines(store.items, pins));
	const quotaFull = $derived(store.quota !== undefined && store.quota.allowed > 0 && store.quota.used >= store.quota.allowed);

	const STATUS_ROWS = [
		{ key: 'running', dot: 'bg-success', label: () => m['machine.status.running']() },
		{ key: 'paused', dot: 'bg-warning', label: () => m['machine.status.paused']() },
		{ key: 'stopped', dot: 'bg-muted-foreground', label: () => m['machine.status.stopped']() }
	] as const;
</script>

{#snippet machineRow(vm: VmListItem, greyed: boolean)}
	{const href = $derived(resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) }))}
	<li>
		<a
			{href}
			class="flex items-center gap-3 px-5 py-2.5 text-sm transition-colors hover:bg-accent pv-focus"
			data-testid={greyed ? 'dashboard-fleet-vm-off' : 'dashboard-fleet-vm-on'}
		>
			<span
				class="inline-block size-1.5 shrink-0 rounded-full {vm.status === 'running'
					? 'bg-success'
					: vm.status === 'paused'
						? 'bg-warning'
						: 'bg-muted-foreground-subtle'}"
				aria-hidden="true"
			></span>
			<span class="min-w-0 flex-1 truncate font-medium {greyed ? 'text-muted-foreground' : 'text-foreground'}">{vm.name}</span>
			{#if vm.status !== 'paused'}
				<span class="sr-only">{vm.status === 'running' ? m['machine.status.running']() : m['machine.status.stopped']()}</span>
			{/if}
			{#if vm.status === 'paused'}
				<span class="shrink-0 rounded-full bg-warning-soft px-2 py-0.5 text-xs font-medium text-warning-soft-foreground">
					{m['machine.status.paused']()}
				</span>
			{/if}
			<span class="shrink-0 font-mono text-xs text-muted-foreground">{vm.node}</span>
		</a>
	</li>
{/snippet}

<PageHeader title={m['dashboard.title']()} description={m['dashboard.description']()}>
	{#snippet actions()}
		<Button variant="secondary" size="sm" loading={store.loading} onclick={() => void store.load()}>
			{m['common.refresh']()}
		</Button>
	{/snippet}
</PageHeader>

{#if store.loading && !store.loaded}
	<div role="status" aria-live="polite" class="sr-only">{m['common.loading']()}</div>
	<div class="grid gap-4" data-testid="dashboard-skeleton">
		<Skeleton class="h-24 w-full" />
		<Skeleton class="h-32 w-full" />
	</div>
{:else if store.error}
	<Alert>{store.error}</Alert>
{:else if store.loaded}
	<div role="status" aria-live="polite" class="sr-only">{m['admin.dashboard.loaded']()}</div>
	{#if store.total === 0}
		<FirstRunCard quota={store.quota} />
		<ResourceQuota quota={store.quota} />
	{:else}
		<section class="space-y-6">
			{#if expiring.length > 0}
				<Card pad="none" title={m['dashboard.leasesTitle']()}>
					<ul class="divide-y divide-border" data-testid="dashboard-leases">
						{#each expiring as vm (`${vm.cluster}/${vm.vmid}`)}
							<li class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-5 py-2.5 text-sm">
								<a href={resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) })} class="min-w-0 truncate font-medium text-foreground hover:underline pv-focus">{vm.name}</a>
								{#if vm.lease}<LeaseNotice machine={vm} lease={vm.lease} onExtended={() => void store.load()} />{/if}
							</li>
						{/each}
					</ul>
				</Card>
			{/if}
			<div class="grid grid-cols-1 gap-3 md:grid-cols-2">
				{#if !session.creationBlocked}
					<a
						href={resolve('/vms/create')}
						class="flex min-h-24 items-center gap-3 rounded-xl border border-primary/40 bg-card p-4 transition-colors duration-150 hover:border-primary/70 hover:shadow-raised pv-focus"
						data-testid="dashboard-create-machine"
					>
						<span class="grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-primary-solid text-primary-foreground">
							<MonitorIcon class="h-5 w-5" />
						</span>
						<span class="flex min-w-0 flex-col">
							<span class="text-sm font-semibold text-foreground">{m['dashboard.createMachine']()}</span>
							<span class="text-xs text-muted-foreground">{m['dashboard.createMachineHint']()}</span>
						</span>
					</a>
				{/if}

				{#if store.quota}
					<div class="flex min-h-24 flex-col justify-center gap-2 rounded-xl border border-border bg-card p-4" data-testid="dashboard-quota">
						<div class="flex items-center gap-3">
							<span class="grid h-10 w-10 shrink-0 place-items-center rounded-lg {quotaFull ? 'bg-warning-soft text-warning-soft-foreground' : 'bg-muted text-muted-foreground'}">
								<FeatureQuotasIcon class="h-5 w-5" />
							</span>
							<span class="flex min-w-0 flex-col">
								<span class="text-sm font-semibold text-foreground">{m['dashboard.quotaTitle']()}</span>
								<span class="text-xs {quotaFull ? 'font-medium text-foreground' : 'text-muted-foreground'}">
									{#if store.quota.allowed < 0}
										{m['dashboard.quotaUnlimited']()}
									{:else}
										{m['vms.list.allowanceMeterLabel']({ used: store.quota.used, allowed: store.quota.allowed })}
									{/if}
								</span>
							</span>
						</div>
						<ResourceQuota quota={store.quota} />
						{#if store.quota.allowed > 0 && store.quota.allowed <= MAX_SEGMENTS}
							<AllowanceMeter
								used={store.quota.used}
								limit={store.quota.allowed}
								label={m['vms.list.allowanceMeterLabel']({ used: store.quota.used, allowed: store.quota.allowed })}
							/>
						{/if}
						{#if quotaFull}
							<QuotaRequestPanel currentQuota={store.quota.allowed} />
						{/if}
					</div>
				{/if}
			</div>

			<Card pad="none">
				<div class="flex flex-wrap items-center gap-x-6 gap-y-3 px-5 py-4 text-sm" data-testid="dashboard-fleet">
					<p class="font-semibold text-foreground">
						{m['dashboard.fleetTitle']()}
						<span class="ml-1 font-normal text-muted-foreground" data-testid="dashboard-fleet-total">
							{m['admin.dashboard.vmTotal']({ count: store.total })}
						</span>
					</p>
					<ul class="flex flex-wrap items-center gap-x-5 gap-y-1">
						{#each STATUS_ROWS as row (row.key)}
							<li data-testid="dashboard-fleet-{row.key}">
								<a
									href="{resolve('/vms')}?status={row.key}"
									class="flex items-center gap-2 rounded-md transition-colors hover:text-foreground pv-focus"
								>
									<span class="h-2 w-2 shrink-0 rounded-full {row.dot}" aria-hidden="true"></span>
									<span class="text-muted-foreground">{row.label()}</span>
									<span class="font-mono font-semibold tabular-nums text-foreground">{counts[row.key]}</span>
								</a>
							</li>
						{/each}
					</ul>
					<a href={resolve('/vms')} class="text-xs font-medium text-primary hover:underline pv-focus lg:ml-auto" data-testid="dashboard-fleet-all">
						{m['dashboard.allMachines']()}
					</a>
				</div>
				{#if allOff}
					<p class="border-t border-border px-5 py-2.5 text-sm text-muted-foreground" data-testid="dashboard-fleet-all-off">
						{m['dashboard.allOff']()}
					</p>
				{/if}
				<ul class="divide-y divide-border border-t border-border" data-testid="dashboard-fleet-list">
					{#each fleet.started as vm (`${vm.cluster}/${vm.vmid}`)}
						{@render machineRow(vm, false)}
					{/each}
					{#each fleet.stopped as vm (`${vm.cluster}/${vm.vmid}`)}
						{@render machineRow(vm, true)}
					{/each}
				</ul>
			</Card>

			{#if pinned.length > 0}
				<Card pad="none" title={m['dashboard.pinnedTitle']()}>
					<ul class="divide-y divide-border" data-testid="dashboard-pinned">
						{#each pinned as vm (`${vm.cluster}/${vm.vmid}`)}
							{const href = $derived(resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) }))}
							<li>
								<a {href} class="flex items-center gap-3 px-5 py-2.5 text-sm transition-colors hover:bg-accent pv-focus" data-testid="dashboard-pinned-vm">
									<span
										class="inline-block size-1.5 shrink-0 rounded-full {vm.status === 'running'
											? 'bg-success'
											: vm.status === 'paused'
												? 'bg-warning'
												: 'bg-muted-foreground-subtle'}"
										aria-hidden="true"
									></span>
									<span class="min-w-0 flex-1 truncate font-medium text-foreground">{vm.name}</span>
									<span class="shrink-0 font-mono text-xs text-muted-foreground">{vm.node}</span>
								</a>
							</li>
						{/each}
					</ul>
				</Card>
			{/if}
		</section>
	{/if}
{/if}
