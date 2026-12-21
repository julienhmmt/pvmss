<script lang="ts">
	/**
	 * AppHeader - the top bar on every viewport: brand, search, notifications
 * and the user menu; below 900px it also opens the sidebar drawer.
 * The task-tray toast mirroring effect lives here because AppHeader is
	 * mounted on every viewport.
	 */
	import { untrack } from 'svelte';
	import { getTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { getChromeContext } from './chrome.svelte';
	import { getStatusContext, type Severity } from './status.svelte';
	import MenuIcon from '#lib/shared/ui/icons/MenuIcon.svelte';
	import SearchIcon from '#lib/shared/ui/icons/SearchIcon.svelte';
	import Logo from '#lib/shared/ui/Logo.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { resolve } from '$app/paths';
	import { afterNavigate } from '$app/navigation';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { fetchMyQuotaRequest } from '#lib/features/quota-requests/quota-requests.js';
	import { NotificationsState, quotaNotification } from '#lib/features/notifications/notifications.svelte.js';
	import UserMenu from './UserMenu.svelte';
	import NotificationBell from '#lib/features/notifications/NotificationBell.svelte';

	const tray = getTaskTrayContext();
	const chrome = getChromeContext();
	const toast = getToastContext();
	const session = getSessionContext();
	const status = getStatusContext();
	const clusterName = $derived(session.principal?.clusterDisplayName || session.principal?.cluster || '');
	// Colour is a hint only: the banner under the header states the full status.
	const STATUS_DOT: Record<Severity, string> = {
		none: 'bg-success',
		info: 'bg-success',
		degraded: 'bg-warning',
		unhealthy: 'bg-destructive',
		unknown: 'bg-muted-foreground-subtle'
	};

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
	// Cheap enough to re-ask on every navigation; it is how a decision reaches a user mid-session.
	afterNavigate(() => void checkQuotaDecision());
	// The first navigation can land before the session does.
	$effect(() => {
		if (notifications) void untrack(() => checkQuotaDecision());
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
				notifications?.add({ id: crypto.randomUUID(), kind: settled.kind, message: settled.message, at: new Date().toISOString() });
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

	<a
		href={session.role === 'operator' ? resolve('/admin/vms') : session.isAdmin ? resolve('/admin') : resolve('/dashboard')}
		aria-label={m['chrome.sidebar.brand']()}
		class="rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		data-testid="header-home-link"
	>
		<Logo class="text-foreground" />
	</a>

	{#if clusterName}
		<p class="ml-2 flex h-8 min-w-0 max-w-48 items-center gap-2 rounded-full border border-border bg-card px-3 text-sm text-muted-foreground min-[900px]:ml-4 max-[479px]:hidden" title={clusterName} data-testid="header-cluster">
			<span class="h-2 w-2 shrink-0 rounded-full {STATUS_DOT[status.severity]}" aria-hidden="true"></span>
			<span class="truncate">{clusterName}</span>
		</p>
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

