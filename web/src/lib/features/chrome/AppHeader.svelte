<script lang="ts">
	/**
	 * AppHeader - the top bar on every viewport: brand, search, notifications
 * and the user menu; below 900px it opens the sidebar drawer, above it hides or shows the sidebar.
 * The task-tray toast mirroring effect lives here because AppHeader is
	 * mounted on every viewport.
	 */
	import { untrack } from 'svelte';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { getChromeContext } from './chrome.svelte';
	import { bannerSeverity, getStatusContext } from './status.svelte';
	import { STATUS_DOT, clusterTooltip, statusWord } from './cluster-status';
	import Tooltip from '#lib/shared/ui/Tooltip.svelte';
	import MenuIcon from '#lib/shared/ui/icons/MenuIcon.svelte';
	import SearchIcon from '#lib/shared/ui/icons/SearchIcon.svelte';
	import Logo from '#lib/shared/ui/Logo.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { resolve } from '$app/paths';
	import { afterNavigate } from '$app/navigation';
	import { isUrlWrite } from '#lib/shared/shallow-url.js';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { get } from '#lib/shared/api/client.js';
	import type { VmListResult } from '#lib/features/vms/list.svelte.js';
	import { fetchMyQuotaRequest } from '#lib/features/quota-requests/quota-requests.js';
	import { creationNotification, fetchCreations } from '#lib/features/vm-create/creations.js';
	import { NotificationsState, leaseNotification, quotaNotification } from '#lib/features/notifications/notifications.svelte.js';
	import UserMenu from './UserMenu.svelte';
	import NotificationBell from '#lib/features/notifications/NotificationBell.svelte';

	const tray = getTaskTrayContext();
	const chrome = getChromeContext();
	const toast = getToastContext();
	const session = getSessionContext();
	const status = getStatusContext();
	const clusterName = $derived(session.principal?.clusterDisplayName || session.principal?.cluster || '');
	// The severity the banner shows, so the pill never disagrees with it.
	const severity = $derived(bannerSeverity({ severity: status.severity, isAdmin: session.isAdmin }));

	const clusterTip = $derived(
		session.principal
			? clusterTooltip({
					name: clusterName,
					cluster: session.principal.cluster,
					severity,
					counts: status.clusterDownCounts,
					user: session.principal.displayName || session.principal.username,
					provider: session.principal.provider,
					pool: session.principal.pool,
					checkedAt: status.raw?.timestamp
				})
			: ''
	);

	const sidebarToggleLabel = $derived(chrome.sidebarCollapsed ? m['chrome.sidebar.show']() : m['chrome.sidebar.hide']());

	// Pool users only: admins see pending work through the sidebar chips.
	// The palette shortcut as the user's keyboard writes it.
	const paletteKeys = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent) ? '⌘K' : 'Ctrl K';
	const notificationUser = $derived(session.isAdmin ? null : session.principal?.username ?? null);
	const notifications = $derived(notificationUser === null ? null : new NotificationsState(notificationUser));
	async function checkQuotaDecision(): Promise<void> {
		if (notifications === null) return;
		try {
			notifications.add(quotaNotification(await fetchMyQuotaRequest()));
		} catch {
			// Best effort: the bell simply shows nothing new.
		}
	}
	/** Clones started before this page loaded: running ones go back to the task
	 *  tray, finished ones to the bell. */
	async function recoverCreations(): Promise<void> {
		const bell = notifications;
		if (bell === null) return;
		try {
			const creations = await fetchCreations();
			// The user may have changed while the request ran.
			if (bell !== notifications) return;
			tray.resume(creations);
			for (const creation of creations) bell.add(creationNotification(creation));
		} catch {
			// Best effort: the machine list still shows what exists.
		}
	}
	async function checkLeases(): Promise<void> {
		const bell = notifications;
		if (bell === null) return;
		try {
			const { items } = await get<VmListResult>('/api/v1/vms?lease=expiring&sortBy=expiry');
			bell.setLeases(items.map((vm) => leaseNotification(vm, resolve('/vms/[cluster]/[vmid]', { cluster: vm.cluster, vmid: String(vm.vmid) }))));
		} catch {
			// Best effort: the machine list and the dashboard show the same warning.
		}
	}
	function checkServer(): void {
		void checkQuotaDecision();
		void checkLeases();
	}
	// Cheap enough to re-ask on every navigation; it is how a decision or a lease reaches a user mid-session.
	afterNavigate((navigation) => {
		if (!isUrlWrite(navigation)) checkServer();
	});
	// The first navigation can land before the session does.
	$effect(() => {
		if (notifications) {
			untrack(checkServer);
			void untrack(() => recoverCreations());
		}
	});
	$effect(() => {
		chrome.notifications = notifications;
	});

	let dismissTimer: ReturnType<typeof setTimeout> | null = null;
	$effect(() => {
		if (tray.toast !== null) {
			if (dismissTimer !== null) clearTimeout(dismissTimer);
			dismissTimer = setTimeout(() => tray.clearToast(), 5000);
			const settled = tray.toast;
			untrack(() => {
				toast.push({ variant: settled.kind, message: settled.message });
				notifications?.add({
					id: settled.id ?? crypto.randomUUID(),
					kind: settled.kind,
					message: settled.message,
					at: settled.at ?? new Date().toISOString()
				});
			});
		}
	});
</script>

<header
	class="sticky top-0 z-30 flex h-14 items-center gap-2 border-b border-border bg-background px-3 min-[900px]:px-5"
	aria-label={m['chrome.header.ariaLabel']()}
>
	<button
		type="button"
		class="inline-flex min-[900px]:hidden h-10 w-10 pointer-coarse:h-11 pointer-coarse:w-11 items-center justify-center rounded-control text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		aria-label={m['chrome.sidebar.drawerOpen']()}
		aria-expanded={chrome.sidebarOpen}
		aria-controls="app-sidebar-drawer"
		onclick={() => chrome.openSidebar()}
		data-testid="sidebar-menu-button"
	>
		<MenuIcon />
	</button>
	<button
		type="button"
		class="hidden min-[900px]:inline-flex h-10 w-10 shrink-0 pointer-coarse:h-11 pointer-coarse:w-11 items-center justify-center rounded-control text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		aria-label={sidebarToggleLabel}
		title={sidebarToggleLabel}
		aria-expanded={!chrome.sidebarCollapsed}
		onclick={() => chrome.toggleSidebarCollapsed()}
		data-testid="sidebar-collapse-button"
	>
		<MenuIcon />
	</button>

	<a
		href={session.role === 'operator' ? resolve('/admin/vms') : session.isAdmin ? resolve('/admin') : resolve('/dashboard')}
		aria-label={m['chrome.sidebar.brand']()}
		class="rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		data-testid="header-home-link"
	>
		<Logo class="text-foreground" />
	</a>

	{#if clusterName}
		<div class="ml-2 min-w-0 max-w-48 min-[900px]:ml-4 max-[479px]:hidden">
			<Tooltip text={clusterTip} position="bottom">
				<p class="flex h-8 min-w-0 items-center gap-2 rounded-full border border-border bg-card px-3 text-sm text-muted-foreground" data-testid="header-cluster">
					<span class="h-2 w-2 shrink-0 rounded-full {STATUS_DOT[severity]}" aria-hidden="true"></span>
					<span class="truncate">{clusterName}</span>
					<span class="sr-only">{statusWord(severity)}</span>
				</p>
			</Tooltip>
		</div>
	{/if}

	<div class="flex-1"></div>
	<button
		type="button"
		class="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-control border border-muted-foreground-subtle/50 bg-card text-foreground transition-colors pv-focus hover:border-muted-foreground-subtle hover:bg-muted"
		aria-label={m['palette.open']()}
		title={paletteKeys}
		onclick={() => chrome.openPalette()}
		data-testid="palette-open"
	>
		<SearchIcon class="h-4 w-4 shrink-0" />
	</button>
	{#if notifications}
		<NotificationBell state={notifications} />
	{/if}
	<UserMenu />
</header>

