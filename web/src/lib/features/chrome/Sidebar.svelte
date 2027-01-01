<script lang="ts">
	/**
	 * Workspace rail (DESIGN.md §5). Active nav uses a solid accent fill;
	 * chips and the avatar stay transparent with an outline because a white
	 * wash would lose AA contrast. Below 900px the same markup becomes the
	 * drawer driven by ChromeState.sidebarOpen. Brand, search, notifications and
 * the account menu live in AppHeader.
	 */
	import { onMount } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { isUrlWrite } from '#lib/shared/shallow-url.js';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { ADMIN_NAV_GROUPS, adminNavGroups, type SidebarIconName } from './admin-nav-items.svelte';
	import { SidebarNavigationState } from './sidebar-navigation.svelte';
	import ChevronDownIcon from '#lib/shared/ui/icons/ChevronDownIcon.svelte';
	import PalettePreview from './PalettePreview.svelte';
	import ThemeToggle from './ThemeToggle.svelte';
	import { getThemeContext, PALETTE_NAMES, PALETTES } from './theme.svelte';
	import { getChromeContext } from './chrome.svelte';
	import { bannerSeverity, getStatusContext } from './status.svelte';
	import { STATUS_DOT, statusWord } from './cluster-status';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getPowerActionsContext } from '#lib/features/tasks/power-actions.svelte.js';
	import { get } from '#lib/shared/api/client.js';
	import { fetchAdminQuotaRequests } from '#lib/features/quota-requests/quota-requests.js';
	import type { VmListItem, VmListResult } from '#lib/features/vms/list.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import SidebarIcon from './SidebarIcon.svelte';
	import { orderPinnedFirst, pinKey, readPins, togglePin } from './pinned-vms';
	import { isRecentlyDeletedVm } from '#lib/features/vms/recently-deleted.js';

	const session = getSessionContext();
	const theme = getThemeContext();
	let themeOpen = $state(false);
	const chrome = getChromeContext();
	const tray = getTaskTrayContext();
	const powerActions = getPowerActionsContext();

	// "My machines" count chip: every machine the user owns (the list API's
	// total). Failed creations never exist server-side, so they are not in it.
	let machineCount = $state.raw<number | null>(null);
	async function loadMachineCount(): Promise<void> {
		if (session.principal === null || session.isAdmin) return;
		try {
			const result = await get<VmListResult>('/api/v1/vms?pageSize=1');
			machineCount = result.total;
		} catch {
			machineCount = null;
		}
	}
	onMount(() => {
		void loadMachineCount();
	});
	// A deletion is not a tracked task and lands on the machine list: refresh
	// the chip there so it does not keep counting the deleted machine.
	afterNavigate(({ from, to }) => {
		if (from === null || to?.url.pathname !== '/vms' || session.principal === null || session.isAdmin) return;
		// The drawer list carries the count too; reload it when it is on screen or holds pins.
		if (machinesLoaded) void loadMachines();
		else void loadMachineCount();
	});

	// Admin "Quota requests" chip: requests waiting for a decision. Refreshed
	// on every navigation so approving or denying one updates it.
	const quotaRequestsHref = resolve('/admin/quota-requests');
	let pendingQuotaCount = $state.raw(0);
	async function loadPendingQuotaCount(): Promise<void> {
		if (!session.isAdmin) return;
		try {
			pendingQuotaCount = (await fetchAdminQuotaRequests('pending')).length;
		} catch {
			pendingQuotaCount = 0;
		}
	}
	afterNavigate((navigation) => {
		if (!isUrlWrite(navigation)) void loadPendingQuotaCount();
	});

	// "Activity" count chip: operations in flight right now - creations and
	// snapshot work the tray polls, plus power actions converging.
	const activityCount = $derived(tray.tasks.length + powerActions.size);

	// Machines drawer (below the "Machines" nav link): a small owned-VMs list
	// a pool user can pop open without leaving whatever page they're on.
	// Admins have no personal pool (never own VMs), so the link is hidden.
	let machinesOpen = $state(!session.isAdmin);
	let machinesVms = $state.raw<VmListItem[]>([]);
	let machinesLoading = $state.raw(false);
	let machinesLoaded = $state.raw(false);
	/** The last load failed: say so, an empty list would read as "no machines". */
	let machinesFailed = $state.raw(false);

	// Pinned machines stay in the drawer even when it is closed, and lead it when open.
	const pinUser = $derived(session.principal?.username ?? '');
	let pins = $state.raw<ReadonlySet<string>>(new Set());
	const DRAWER_LIMIT = 5;
	const drawerVms = $derived(
		machinesOpen
			? orderPinnedFirst(machinesVms, pins, DRAWER_LIMIT)
			: machinesVms.filter((vm) => pins.has(pinKey(vm)))
	);
	function onTogglePin(vm: VmListItem): void {
		pins = togglePin(pinUser, pins, pinKey(vm));
	}
	onMount(() => {
		if (session.isAdmin) return;
		if (pinUser !== '') pins = readPins(pinUser);
		void loadMachines();
	});

	async function loadMachines(): Promise<void> {
		machinesLoading = true;
		try {
			// shortcut: pinned machines are found in the first 50 by name; add an ids filter if pools grow past that.
			const result = await get<VmListResult>(`/api/v1/vms?pageSize=${pins.size > 0 ? 50 : DRAWER_LIMIT}&sortBy=vmid&sortDir=desc`);
			// Same suppression as the machine list: Proxmox destroy is async, so the
			// inventory can still report a VM this tab just deleted.
			const items = result.items.filter((vm) => !isRecentlyDeletedVm(vm.cluster, vm.vmid));
			machinesVms = items;
			machineCount = Math.max(0, result.total - (result.items.length - items.length)); // same total: no separate count request
			machinesLoaded = true;
			machinesFailed = false;
		} catch {
			machinesVms = [];
			machinesLoaded = false;
			machinesFailed = true;
		} finally {
			machinesLoading = false;
		}
	}

	function toggleMachines(): void {
		machinesOpen = !machinesOpen;
		if (machinesOpen && !machinesLoaded) void loadMachines();
	}

	onMount(() =>
		tray.onTaskOk(() => {
			// One request per task end: the drawer list carries the count too.
			if (machinesOpen) {
				void loadMachines();
				return;
			}
			machinesLoaded = false;
			void loadMachineCount();
		})
	);

	interface MainNavItem {
		href: string;
		label: () => string;
		icon: SidebarIconName;
		/** Prefix match: /vms also lights up for /vms/create and a detail page. */
		prefix?: boolean;
		/** Count chip, hidden when null or zero. */
		count?: () => number | null;
		/** Accent the count chip (in-flight operations). */
		countAccent?: boolean;
		countLabel?: (count: number) => string;
	}

	// Pool users: the three workspace destinations (DESIGN.md §5). Create and
	// detail are states of "My machines", not items of their own. Admins keep
	// Search here; their Dashboard lives in the admin Overview group. About is
	// reached from the footer and the command palette, not the sidebar.
	const mainNav = $derived<MainNavItem[]>(
		session.isAdmin
			? [{ href: resolve('/search'), label: () => m['chrome.sidebar.navSearch'](), icon: 'search' }]
			: [
					{
						href: resolve('/vms'),
						label: () => m['chrome.sidebar.navMyMachines'](),
						icon: 'vm',
						prefix: true,
						count: () => machineCount,
						countLabel: (count) => m['chrome.sidebar.machinesCount']({ count })
					},
					{
						href: resolve('/activity'),
						label: () => m['chrome.sidebar.navActivity'](),
						icon: 'clock',
						count: () => activityCount,
						countAccent: true,
						countLabel: (count) => m['chrome.sidebar.activityCount']({ count })
					},
					{ href: resolve('/docs'), label: () => m['chrome.sidebar.navHelp'](), icon: 'help', prefix: true }
				]
	);

	const groups = $derived(adminNavGroups(session.role));
	const navigation: SidebarNavigationState = new SidebarNavigationState(ADMIN_NAV_GROUPS.length);

	function isActive(href: string, exact = false): boolean {
		return navigation.isItemActive({ pathname: page.url.pathname, href, exact });
	}

	function isActiveGroup(group: (typeof ADMIN_NAV_GROUPS)[number]): boolean {
		return group.items.some((item) => isActive(item.href, item.exact ?? true));
	}

	function isGroupOpen(index: number): boolean {
		const group = groups[index];
		if (!group) return false;
		return navigation.isGroupOpen({ index, active: isActiveGroup(group) });
	}

	function toggleGroup(index: number): void {
		const group = groups[index];
		if (!group) return;
		navigation.toggleGroup({ index, active: isActiveGroup(group) });
	}

	const docsHref = resolve('/docs');

	// Phones only: the header pill needs 480px, so the cluster and its status live here below that.
	const status = getStatusContext();
	const clusterName = $derived(session.principal?.clusterDisplayName || session.principal?.cluster || '');
	const clusterSeverity = $derived(bannerSeverity({ severity: status.severity, isAdmin: session.isAdmin }));

	function closeDrawer(): void {
		chrome.closeSidebar();
	}

	function statusLabel(status: string): string {
		if (status === 'running') return m['machine.status.running']();
		if (status === 'paused') return m['machine.status.paused']();
		return m['machine.status.stopped']();
	}
</script>

<aside
	class="flex h-full w-[236px] shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground"
	aria-label={m['chrome.sidebar.ariaLabel']()}
	data-testid="app-sidebar"
>
	{#if clusterName}
		<p class="mx-3 mt-3 flex h-8 min-w-0 items-center gap-2 rounded-full border border-border bg-card px-3 text-sm text-muted-foreground min-[480px]:hidden" title={clusterName} data-testid="sidebar-cluster">
			<span class="h-2 w-2 shrink-0 rounded-full {STATUS_DOT[clusterSeverity]}" aria-hidden="true"></span>
			<span class="truncate">{clusterName}</span>
			<span class="ml-auto shrink-0 text-xs">{statusWord(clusterSeverity)}</span>
		</p>
	{/if}

	<div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-3 py-4">
		<nav class="flex flex-col gap-0.5" aria-label={m['chrome.navbar.ariaLabel']()}>
			{#if !session.isAdmin}
				<p class="px-3 pb-1.5 eyebrow text-muted-foreground-subtle" data-testid="sidebar-workspace-label">
					{m['chrome.sidebar.workspaceLabel']()}
				</p>
			{/if}
			{#each mainNav as item (item.href)}
				{const active = $derived(isActive(item.href, !item.prefix))}
				{const count = $derived(item.count?.() ?? null)}
				{const isMachines = $derived(item.href === resolve('/vms'))}
				<div class="flex flex-col">
					<div
						class="flex items-center rounded-lg text-sm font-medium transition-colors {active
							? 'bg-sidebar-accent text-sidebar-accent-foreground'
							: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
					>
						<a
							href={item.href}
							aria-current={active ? 'page' : undefined}
							class="flex flex-1 items-center gap-2 px-3 py-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
							onclick={closeDrawer}
						>
							<SidebarIcon name={item.icon} />
							<span class="flex-1">{item.label()}</span>
							{#if count !== null && count > 0}
								<span
									class="min-w-5 rounded-full px-1.5 text-center font-mono text-2xs tabular-nums max-[369px]:hidden {active
										? 'border border-sidebar-accent-foreground/40 text-sidebar-accent-foreground'
										: item.countAccent
											? 'bg-primary-solid text-primary-foreground'
											: 'bg-muted text-muted-foreground'}"
									aria-label={item.countLabel?.(count)}
									data-testid="sidebar-count"
								>
									{count}
								</span>
							{/if}
						</a>
						{#if isMachines}
							<button
								type="button"
								aria-expanded={machinesOpen}
								aria-controls="sidebar-machines-drawer"
								aria-label={m['chrome.sidebar.machinesToggle']()}
								class="rounded-lg p-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
								onclick={toggleMachines}
							>
								<svg
									viewBox="0 0 24 24"
									class="h-4 w-4 transition-transform duration-200 {machinesOpen ? 'rotate-180' : ''}"
									fill="none"
									stroke="currentColor"
									stroke-width="2"
									stroke-linecap="round"
									stroke-linejoin="round"
									aria-hidden="true"
								>
									<polyline points="6 9 12 15 18 9" />
								</svg>
							</button>
						{/if}
					</div>
					{#if isMachines && (machinesOpen || drawerVms.length > 0)}
						<ul id="sidebar-machines-drawer" class="ml-5 flex flex-col gap-0.5 border-l border-sidebar-border py-1 pl-2">
							{#if machinesLoading && drawerVms.length === 0}
								<li class="px-2.5 py-1.5 text-xs text-muted-foreground-subtle">{m['common.loading']()}</li>
							{:else if machinesFailed && drawerVms.length === 0}
								<li class="flex flex-wrap items-center gap-x-2 px-2.5 py-1.5 text-xs text-muted-foreground" data-testid="sidebar-machines-error">
									{m['chrome.sidebar.machinesError']()}
									<button type="button" class="rounded font-medium text-primary hover:underline pv-focus" onclick={() => void loadMachines()} data-testid="sidebar-machines-retry">
										{m['common.retry']()}
									</button>
								</li>
							{:else if drawerVms.length === 0}
								<li class="px-2.5 py-1.5 text-xs text-muted-foreground-subtle">{m['chrome.sidebar.machinesEmpty']()}</li>
							{:else}
								{#each drawerVms as vm (vm.vmid + vm.cluster)}
									{const href = $derived(resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) }))}
									{const pinned = $derived(pins.has(pinKey(vm)))}
									{const vmActive = $derived(isActive(href, true))}
									<li class="group/pin relative">
										<a
											{href}
											aria-current={vmActive ? 'page' : undefined}
											class="flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {vmActive
												? 'bg-sidebar-accent font-medium text-sidebar-accent-foreground'
												: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
											onclick={closeDrawer}
										>
											<span
												class="inline-block size-1.5 shrink-0 rounded-full {vm.status === 'running'
													? 'bg-success'
													: vm.status === 'paused'
														? 'bg-warning'
														: 'bg-muted-foreground-subtle'}"
												aria-hidden="true"
											></span>
											<span class="truncate pr-6">{vm.name}</span>
											<span class="sr-only">{statusLabel(vm.status)}</span>
										</a>
										<button
											type="button"
											aria-pressed={pinned}
											aria-label={pinned ? m['chrome.sidebar.unpinMachine']({ name: vm.name }) : m['chrome.sidebar.pinMachine']({ name: vm.name })}
											title={pinned ? m['chrome.sidebar.unpinMachine']({ name: vm.name }) : m['chrome.sidebar.pinMachine']({ name: vm.name })}
											class="absolute top-1/2 right-1 -translate-y-1/2 rounded p-1 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {pinned
												? vmActive ? 'text-sidebar-accent-foreground' : 'text-primary'
												: 'text-muted-foreground-subtle opacity-0 group-hover/pin:opacity-100 pointer-coarse:opacity-100 hover:text-foreground'}"
											onclick={() => onTogglePin(vm)}
											data-testid="sidebar-pin"
										>
											<svg viewBox="0 0 24 24" class="h-3.5 w-3.5" fill={pinned ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2" stroke-linejoin="round" aria-hidden="true">
												<polygon points="12 2 15.1 8.3 22 9.3 17 14.1 18.2 21 12 17.8 5.8 21 7 14.1 2 9.3 8.9 8.3 12 2" />
											</svg>
										</button>
									</li>
								{/each}
								{#if machinesOpen && machineCount !== null && machineCount > drawerVms.length}
									<li>
										<a
											href={resolve('/vms')}
											onclick={closeDrawer}
											class="block rounded-lg px-2.5 py-1.5 text-xs font-medium text-primary hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
											data-testid="sidebar-machines-more"
										>{m['chrome.sidebar.machinesViewMore']({ count: machineCount - drawerVms.length })}</a>
									</li>
								{/if}
							{/if}
						</ul>
					{/if}
				</div>
			{/each}
		</nav>

		{#if session.isAdmin}
			<nav class="flex flex-col gap-1" aria-label={m['chrome.sidebar.navAdmin']()}>
				<p class="px-3 pb-1.5 eyebrow text-muted-foreground-subtle">
					{m['chrome.sidebar.navAdmin']()}
				</p>
				{#each groups as group, index (group.heading())}
					<div class="flex flex-col">
						<button
							type="button"
							aria-expanded={isGroupOpen(index)}
							aria-controls="admin-nav-group-{index}"
							class="w-full flex items-center gap-2 rounded-lg px-3 py-2 text-left text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {isActiveGroup(group)
								? 'text-foreground'
								: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
							onclick={() => toggleGroup(index)}
						>
							<SidebarIcon name={group.icon} />
							<span class="flex-1">{group.heading()}</span>
							<svg
								viewBox="0 0 24 24"
								class="h-4 w-4 transition-transform duration-200 {isGroupOpen(index) ? 'rotate-180' : ''}"
								fill="none"
								stroke="currentColor"
								stroke-width="2"
								stroke-linecap="round"
								stroke-linejoin="round"
								aria-hidden="true"
							>
								<polyline points="6 9 12 15 18 9" />
							</svg>
						</button>
						{#if isGroupOpen(index)}
							<ul id="admin-nav-group-{index}" class="ml-5 flex flex-col gap-0.5 border-l border-sidebar-border py-1 pl-2">
								{#each group.items as item (item.href)}
									{const detail = $derived(item.detail?.(page.url.pathname) ?? null)}
									{const active = $derived(detail === null && isActive(item.href, item.exact ?? true))}
									<li>
										<a
											href={item.href}
											aria-current={active ? 'page' : undefined}
											class="flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {active
												? 'bg-sidebar-accent font-medium text-sidebar-accent-foreground'
												: detail
													? 'font-medium text-foreground hover:bg-muted'
													: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
											onclick={closeDrawer}
										>
											<span class="flex-1">{item.label()}</span>
											{#if item.href === quotaRequestsHref && pendingQuotaCount > 0}
												<span
													class="min-w-5 rounded-full px-1.5 text-center font-mono text-2xs tabular-nums {active
												? 'border border-sidebar-accent-foreground/40 text-sidebar-accent-foreground'
												: 'bg-primary-solid text-primary-foreground'}"
													aria-label={m['admin.dashboard.alert.quotaRequestsPending']({ count: pendingQuotaCount })}
													data-testid="sidebar-quota-count"
												>
													{pendingQuotaCount}
												</span>
											{/if}
										</a>
										{#if detail}
											<ul class="ml-3 border-l border-sidebar-border pl-2">
												<li>
													<a
														href={detail.href}
														aria-current="page"
														title={detail.title}
														data-testid="sidebar-detail-item"
														class="block truncate rounded-lg bg-sidebar-accent px-2.5 py-1 text-sm font-medium text-sidebar-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
														onclick={closeDrawer}
													>
														{detail.label}
													</a>
												</li>
											</ul>
										{/if}
									</li>
								{/each}
							</ul>
						{/if}
					</div>
				{/each}
			</nav>
		{/if}
	</div>

	{#if session.isAdmin}
		<div class="mt-auto border-t border-sidebar-border px-3 py-4">
			<a
				href={docsHref}
				aria-current={isActive(docsHref) ? 'page' : undefined}
				class="flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {isActive(docsHref)
					? 'bg-sidebar-accent text-sidebar-accent-foreground'
					: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
				onclick={closeDrawer}
			>
				<SidebarIcon name="help" />
				{m['chrome.header.docs']()}
			</a>
		</div>
	{/if}

	<div class="flex shrink-0 flex-col-reverse border-t border-sidebar-border p-3">
		<button
			type="button"
			class="flex w-full items-center gap-1.5 rounded-lg px-1 py-2 text-sm font-medium hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
			aria-expanded={themeOpen}
			aria-controls="sidebar-theme-options"
			data-testid="sidebar-theme"
			onclick={() => (themeOpen = !themeOpen)}
		>
			<svg class="size-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
				<path d="M9 13 18.5 3.5a2.1 2.1 0 0 1 3 3L12 16M9 13l3 3M9 13c-5-1-3 5-7 7 6 2 11-1 10-4" />
			</svg>
			{m['account.appearanceTitle']()}
			<span class="ml-auto text-xs font-normal capitalize text-muted-foreground">{theme.current === 'dark' ? PALETTE_NAMES[theme.palette] : m['nav.theme.light']()}</span>
			<ChevronDownIcon class="size-4 {themeOpen ? '' : 'rotate-180'}" />
		</button>
		<div id="sidebar-theme-options" hidden={!themeOpen} class="mb-2 max-h-[50dvh] overflow-y-auto rounded-xl border border-sidebar-border bg-card p-2">
			<div class="flex items-center justify-between gap-1">
				<span class="text-xs font-medium">{m['nav.theme.mode']()}</span>
				<ThemeToggle />
			</div>
			<fieldset class="mt-3">
				<legend class="mb-1 text-xs text-muted-foreground">{m['account.paletteTitle']()}</legend>
				<div class="grid gap-1">
					{#each PALETTES as palette (palette)}
						<label class="flex cursor-pointer items-center gap-2.5 rounded-lg p-2 text-sm capitalize hover:bg-muted has-checked:bg-muted has-focus-visible:ring-2 has-focus-visible:ring-ring">
							<input class="sr-only peer" type="radio" name="sidebar-palette" value={palette}
								checked={theme.palette === palette} onchange={() => theme.setPalette(palette)} />
							<PalettePreview {palette} compact />
							<span class="text-muted-foreground peer-checked:font-semibold peer-checked:text-foreground">{PALETTE_NAMES[palette]}</span>
							{#if theme.palette === palette}
								<svg class="ml-auto size-4 text-primary" aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
									<path d="m3 8 3 3 7-7" />
								</svg>
							{/if}
						</label>
					{/each}
				</div>
			</fieldset>
		</div>
	</div>
</aside>
