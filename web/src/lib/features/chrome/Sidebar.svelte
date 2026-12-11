<script lang="ts">
	/**
	 * Sidebar - the Calm workspace rail (DESIGN.md §5). Pool users get the
	 * three-item workspace nav (My machines, Activity, Help & guides) under a
	 * "Personal workspace" label, and a bottom block with a reassurance note,
	 * preferences and an account link. Admins keep their Search / About items
	 * and the collapsible admin groups (Overview holds their Dashboard); they have no personal
	 * pool, so no machines, activity or account link. Active nav uses
	 * aria-current="page" + the solid orange fill. Chips and the account
	 * avatar on that fill stay transparent with an outline: a translucent
	 * white wash would drop their white-on-orange contrast below AA.
	 *
	 * Below 900px the same markup becomes a drawer (T035): the parent layout
	 * mounts it inside a Dialog-style overlay driven by ChromeState.sidebarOpen.
	 */
	import { onMount } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { ADMIN_NAV_GROUPS, type SidebarIconName } from './admin-nav-items.svelte';
	import { SidebarNavigationState } from './sidebar-navigation.svelte';
	import { getChromeContext } from './chrome.svelte';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getPowerActionsContext } from '#lib/features/tasks/power-actions.svelte.js';
	import { get } from '#lib/shared/api/client.js';
	import { fetchAdminQuotaRequests } from '#lib/features/quota-requests/quota-requests.js';
	import type { VmListItem, VmListResult } from '#lib/features/vms/list.svelte.js';
	import { goto } from '$app/navigation';
	import { m } from '#lib/paraglide/messages.js';
	import SidebarIcon from './SidebarIcon.svelte';
	import { accountInitials } from '#lib/shared/initials.js';
	import Logo from '#lib/shared/ui/Logo.svelte';
	import SearchIcon from '#lib/shared/ui/icons/SearchIcon.svelte';
	import NotificationBell from '#lib/features/notifications/NotificationBell.svelte';
	import LanguageSwitcher from './LanguageSwitcher.svelte';
	import ThemeToggle from './ThemeToggle.svelte';
	import { orderPinnedFirst, pinKey, readPins, togglePin } from './pinned-vms';

	const session = getSessionContext();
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
		if (from !== null && to?.url.pathname === '/vms') void loadMachineCount();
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
	afterNavigate(() => {
		void loadPendingQuotaCount();
	});

	// "Activity" count chip: operations in flight right now - creations and
	// snapshot work the tray polls, plus power actions converging.
	const activityCount = $derived(tray.tasks.length + powerActions.size);

	const initials = $derived(accountInitials(session.principal?.displayName || session.principal?.username || ''));

	// Machines drawer (below the "Machines" nav link): a small owned-VMs list
	// a pool user can pop open without leaving whatever page they're on.
	// Admins have no personal pool (never own VMs), so the link is hidden.
	let machinesOpen = $state(!session.isAdmin);
	let machinesVms = $state.raw<VmListItem[]>([]);
	let machinesLoading = $state.raw(false);
	let machinesLoaded = $state.raw(false);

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
			machinesVms = result.items;
			machineCount = result.total; // same total: no separate count request
			machinesLoaded = true;
		} catch {
			machinesVms = [];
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
	// Search and About here; their Dashboard lives in the admin Overview group.
	const mainNav = $derived<MainNavItem[]>(
		session.isAdmin
			? [
					{ href: resolve('/search'), label: () => m['chrome.sidebar.navSearch'](), icon: 'search' },
					{ href: resolve('/about'), label: () => m['chrome.sidebar.navAbout'](), icon: 'info' }
				]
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

	const navigation: SidebarNavigationState = new SidebarNavigationState(ADMIN_NAV_GROUPS.length);

	function isActive(href: string, exact = false): boolean {
		return navigation.isItemActive({ pathname: page.url.pathname, href, exact });
	}

	function isActiveGroup(group: (typeof ADMIN_NAV_GROUPS)[number]): boolean {
		return group.items.some((item) => isActive(item.href, item.exact ?? true));
	}

	function isGroupOpen(index: number): boolean {
		const group = ADMIN_NAV_GROUPS[index];
		if (!group) return false;
		return navigation.isGroupOpen({ index, active: isActiveGroup(group) });
	}

	function toggleGroup(index: number): void {
		const group = ADMIN_NAV_GROUPS[index];
		if (!group) return;
		navigation.toggleGroup({ index, active: isActiveGroup(group) });
	}

	const docsHref = resolve('/docs');

	function closeDrawer(): void {
		chrome.closeSidebar();
	}

	async function handleLogout(): Promise<void> {
		await session.logout();
		await goto(resolve('/login'));
	}
	// The palette shortcut as the user's keyboard writes it.
	const paletteKeys = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent) ? '⌘K' : 'Ctrl K';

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
	<div class="flex flex-col gap-2 px-3 pt-5">
		<div class="flex items-center justify-between gap-2 px-2">
			<!-- The brand is the way home: admins to their dashboard, pool users to theirs. -->
			<a
				href={session.isAdmin ? resolve('/admin') : resolve('/dashboard')}
				aria-label={m['chrome.sidebar.brand']()}
				class="rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
				onclick={closeDrawer}
				data-testid="sidebar-home-link"
			>
				<Logo />
			</a>
			{#if chrome.notifications}<NotificationBell state={chrome.notifications} />{/if}
		</div>
		{#if session.principal?.clusterDisplayName || session.principal?.cluster}
			{@const clusterName = session.principal.clusterDisplayName || session.principal.cluster}
			<p class="mx-2 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground" title={clusterName} data-testid="sidebar-cluster">
				<svg viewBox="0 0 24 24" class="h-3.5 w-3.5 shrink-0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<rect x="3" y="4" width="18" height="7" rx="1.5" />
					<rect x="3" y="13" width="18" height="7" rx="1.5" />
					<line x1="7" y1="7.5" x2="7.01" y2="7.5" />
					<line x1="7" y1="16.5" x2="7.01" y2="16.5" />
				</svg>
				<span class="truncate">{clusterName}</span>
			</p>
		{/if}
		<button
			type="button"
			class="mt-3 inline-flex h-9 items-center gap-2 rounded-lg border border-sidebar-border bg-background/60 px-2.5 text-sm text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
			onclick={() => chrome.openPalette()}
			data-testid="palette-open"
		>
			<SearchIcon class="h-4 w-4 shrink-0" />
			<span class="min-w-0 flex-1 truncate text-left">{m['chrome.sidebar.navSearch']()}</span>
			<kbd class="rounded border border-border bg-muted px-1.5 font-mono text-2xs">{paletteKeys}</kbd>
		</button>
	</div>

	<div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-3 py-4">
		<nav class="flex flex-col gap-0.5" aria-label={m['chrome.navbar.ariaLabel']()}>
			{#if !session.isAdmin}
				<p class="px-3 pb-1.5 eyebrow text-muted-foreground-subtle" data-testid="sidebar-workspace-label">
					{m['chrome.sidebar.workspaceLabel']()}
				</p>
			{/if}
			{#each mainNav as item (item.href)}
				{@const active = isActive(item.href, !item.prefix)}
				{@const count = item.count?.() ?? null}
				{@const isMachines = item.href === resolve('/vms')}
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
							{:else if drawerVms.length === 0}
								<li class="px-2.5 py-1.5 text-xs text-muted-foreground-subtle">{m['chrome.sidebar.machinesEmpty']()}</li>
							{:else}
								{#each drawerVms as vm (vm.vmid + vm.cluster)}
									{@const href = resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) })}
									{@const pinned = pins.has(pinKey(vm))}
									{@const vmActive = isActive(href, true)}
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
				{#each ADMIN_NAV_GROUPS as group, index (group.heading())}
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
									{@const detail = item.detail?.(page.url.pathname) ?? null}
									{@const active = detail === null && isActive(item.href, item.exact ?? true)}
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

	<div class="mt-auto flex flex-col gap-3 border-t border-sidebar-border px-3 pb-5 pt-4">
		{#if session.isAdmin}
			<a
				href={docsHref}
				aria-current={isActive(docsHref) ? 'page' : undefined}
				class="flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {isActive(docsHref)
					? 'bg-sidebar-accent text-sidebar-accent-foreground'
					: 'text-muted-foreground hover:bg-muted hover:text-foreground'}"
			>
				<SidebarIcon name="help" />
				{m['chrome.header.docs']()}
			</a>
		{/if}
		<div class="flex items-center justify-between gap-2 px-1" role="group" aria-label={m['chrome.sidebar.preferences']()}>
			<LanguageSwitcher />
			<ThemeToggle />
		</div>

		{#if session.principal}
			{@const accountHref = resolve('/profile')}
			{@const accountActive = isActive(accountHref, true)}
			<!-- One account card: the profile link fills it, sign-out sits at its
			     edge as an icon button (named by aria-label and title). -->
			<div class="flex items-center gap-1 rounded-xl border border-sidebar-border bg-muted/40 p-1">
				<a
					href={accountHref}
					aria-current={accountActive ? 'page' : undefined}
					aria-label={m['chrome.sidebar.accountLink']({ name: session.principal.displayName || session.principal.username })}
					class="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg px-1.5 py-1.5 transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {accountActive
						? 'bg-sidebar-accent'
						: 'hover:bg-card'}"
					onclick={closeDrawer}
					data-testid="sidebar-account-link"
				>
					<span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-xs font-semibold {accountActive
						? 'border border-sidebar-accent-foreground/40 text-sidebar-accent-foreground'
						: 'bg-muted text-muted-foreground'}" aria-hidden="true">
						{initials}
					</span>
					<span class="flex min-w-0 flex-1 flex-col">
						<span class="truncate text-sm font-medium leading-tight {accountActive ? 'text-sidebar-accent-foreground' : 'text-foreground'}">{session.principal.displayName || session.principal.username}</span>
						<span class="truncate text-xs {accountActive ? 'text-sidebar-accent-foreground' : 'text-muted-foreground'}">
							{session.isAdmin ? m['chrome.sidebar.adminLabel']() : m['chrome.sidebar.accountLabel']()}
						</span>
					</span>
				</a>
				<button
					type="button"
					class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
					onclick={handleLogout}
					data-testid="sidebar-logout-button"
					aria-label={m['auth.logout']()}
					title={m['auth.logout']()}
				>
					<svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
						<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
						<polyline points="16 17 21 12 16 7" />
						<line x1="21" y1="12" x2="9" y2="12" />
					</svg>
				</button>
			</div>
		{/if}
	</div>
</aside>
