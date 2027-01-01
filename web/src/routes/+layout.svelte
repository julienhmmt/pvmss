<script lang="ts">
	import type { Snippet } from 'svelte';
	import { onDestroy, onMount } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { page } from '$app/state';
	import { afterNavigate, goto, onNavigate } from '$app/navigation';
	import { resolve as resolvePath } from '$app/paths';
	import '../app.css';
	import '#lib/styles/prose.css';
	import { setTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { setTaskOutcomeLedgerContext } from '#lib/features/tasks/task-outcome-ledger.svelte.js';
	import { setPowerActionsContext } from '#lib/features/tasks/power-actions.svelte.js';
	import { canVisit } from '#lib/features/auth/roles.js';
	import { setSessionContext } from '#lib/features/auth/session.svelte.js';
	import { setSetupContext } from '#lib/features/setup/setup.svelte.js';
	import { isPublicPath, loginHref, safeNext } from '#lib/features/auth/public-routes.js';
	import { currentUrl, isUrlWrite } from '#lib/shared/shallow-url.js';
	import { GITHUB_URL } from '#lib/shared/links.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import AuthRequired from '#lib/features/auth/AuthRequired.svelte';
	import { get, MAINTENANCE_EVENT, UNAUTHORIZED_EVENT } from '#lib/shared/api/client.js';
	import { setLocaleContext } from '#lib/features/chrome/locale.svelte.js';
	import { clickCreateShortcut } from '#lib/features/chrome/create-shortcut.js';
	import { setThemeContext } from '#lib/features/chrome/theme.svelte.js';
	import { setStatusContext } from '#lib/features/chrome/status.svelte.js';
	import { setChromeContext } from '#lib/features/chrome/chrome.svelte.js';
	import Sidebar from '#lib/features/chrome/Sidebar.svelte';
	import AppHeader from '#lib/features/chrome/AppHeader.svelte';
	import HeaderLite from '#lib/features/chrome/HeaderLite.svelte';
	import { setAnnouncementsContext } from '#lib/features/announcements/announcements.svelte.js';
	import AnnouncementBanner from '#lib/features/announcements/AnnouncementBanner.svelte';
	import MaintenanceScreen from '#lib/features/announcements/MaintenanceScreen.svelte';
	import StatusBanner from '#lib/features/chrome/StatusBanner.svelte';
	import MotionToggle from '#lib/features/chrome/MotionToggle.svelte';
	import ShortcutsDialog from '#lib/features/chrome/ShortcutsDialog.svelte';
	import CommandPalette from '#lib/features/chrome/CommandPalette.svelte';
	import Toaster from '#lib/shared/ui/Toaster.svelte';
	import { setToastContext } from '#lib/shared/ui/toast.svelte.js';
	import ClusterDownOverlay from '#lib/shared/ui/ClusterDownOverlay.svelte';

	import { m } from '#lib/paraglide/messages.js';

	let { children }: { children: Snippet } = $props();

	const tray = setTaskTrayContext();
	onDestroy(() => tray.destroy());

	// Keep creation outcomes available to displayStatus after tasks leave the tray (issue 09).
	const outcomeLedger = setTaskOutcomeLedgerContext();
	// Subscribe immediately and pass the unsubscribe function to onDestroy.
	onDestroy(
		tray.onTaskError((task) => {
			if (task.kind === 'vm_create') {
				outcomeLedger.record(task.cluster, task.vmid, 'failed');
			}
		})
	);

	// Power actions in flight (start, shutdown, ...) - not pollable tasks,
	// so the list and detail register them here for the starting / stopping
	// states, the Activity screen and the sidebar count.
	setPowerActionsContext();

	const session = setSessionContext();
	const setup = setSetupContext();
	let routeChecked = $state(false);
	onMount(async () => {
		await Promise.all([session.load(), setup.load()]);
		routeChecked = true;
	});

	const locale = setLocaleContext();
	const theme = setThemeContext();
	const status = setStatusContext();
	const announcements = setAnnouncementsContext();
	const chrome = setChromeContext();
	const toasts = setToastContext();
	onMount(() => {
		locale.init();
		theme.init();
		status.start();
		announcements.start();
	});
	onDestroy(() => {
		status.stop();
		announcements.stop();
	});

	// A 401 while signed in means the session expired mid-use: one toast and
	// one trip to sign in, coming back here. expire() is false for anonymous
	// visitors and for every 401 after the first.
	onMount(() => {
		const onUnauthorized = (): void => {
			if (!session.expire()) return;
			toasts.info(m['auth.sessionExpired']());
			void goto(loginHref(currentUrl().pathname + currentUrl().search));
		};
		globalThis.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
		return () => globalThis.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized);
	});

	// A refused request shows the maintenance at once instead of at the next poll.
	onMount(() => {
		const onMaintenance = (): void => void announcements.refresh();
		globalThis.addEventListener(MAINTENANCE_EVENT, onMaintenance);
		return () => globalThis.removeEventListener(MAINTENANCE_EVENT, onMaintenance);
	});

	// A sign-in or sign-out changes which announcements the server returns.
	let announcedTo: string | null = null;
	$effect(() => {
		const username = session.principal?.username ?? null;
		if (username === announcedTo) return;
		announcedTo = username;
		void announcements.refresh();
	});

	if (typeof onNavigate === 'function' && typeof document !== 'undefined' && 'startViewTransition' in document) {
		onNavigate((navigation) => {
			if (isUrlWrite(navigation)) return;
			return new Promise((resolve) => {
				void document.startViewTransition(async () => {
					resolve();
					await navigation.complete;
				});
			});
		});
	}

	// DESIGN.md §5/§9: on a screen change the page heading takes focus (so a
	// screen reader announces where the user landed) and the scroll resets.
	// Query-string-only navigations (list search, filters) keep focus where
	// the user is typing.
	let lastPathname: string | null = null;
	afterNavigate((navigation) => {
		const pathname = navigation.to?.url.pathname ?? null;
		const changed = lastPathname !== null && pathname !== lastPathname;
		lastPathname = pathname;
		if (!changed || navigation.type === 'enter') return;
		const heading = document.getElementById('page-heading') ?? document.querySelector('main h1[tabindex="-1"]');
		heading?.focus({ preventScroll: true });
	});

	let version = $state<string | null>(null);
	onMount(async () => {
		try {
			const result = await get<{ version: string }>('/api/v1/public/version');
			version = result.version;
		} catch {
			// Version is informational - a failure leaves the footer silent.
		}
	});

	// Pages that can still function (or are not cluster-dependent) when all
	// clusters are unreachable. Everything else is covered by ClusterDownOverlay.
	const clusterIndependentPaths = new Set([
		'/',
		'/docs',
		'/profile',
		'/login',
		'/admin/login',
		'/account-disabled',
		'/admin/clusters',
		'/admin/settings',
		'/admin/announcements',
		'/admin/appinfo',
		'/admin/docs',
		'/admin/tags',
		'/admin/profiles'
	]);

	// Treat dynamic docs as cluster-independent; all other /admin/* pages need
	// at least one reachable cluster.
	function isClusterIndependent(path: string): boolean {
		if (clusterIndependentPaths.has(path)) return true;
		return path.startsWith('/docs/');
	}

	onMount(() => {
		window.addEventListener('keydown', handleGlobalShortcut);
		return () => window.removeEventListener('keydown', handleGlobalShortcut);
	});

	function handleGlobalShortcut(event: KeyboardEvent): void {
		// Cmd/Ctrl+K works even while typing: it is never text input.
		if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 'k') {
			// A widget that used the key (a console, an editor) keeps it.
			if (!signedIn || event.defaultPrevented) return;
			event.preventDefault();
			chrome.openPalette();
			return;
		}
		if (event.ctrlKey || event.altKey || event.metaKey) return;
		const target = event.target as HTMLElement | null;
		if (target === null) return;
		const isTyping =
			target instanceof HTMLInputElement ||
			target instanceof HTMLTextAreaElement ||
			target instanceof HTMLSelectElement ||
			target.isContentEditable;
		if (isTyping) return;

		if (event.key === '/') {
			event.preventDefault();
			const searchInput = document.querySelector<HTMLInputElement>('input[type="search"], [data-search="true"]');
			searchInput?.focus();
		} else if (event.key === 'n' && !session.restricted) {
			if (clickCreateShortcut()) event.preventDefault();
		} else if (event.key === '?') {
			event.preventDefault();
			shortcutsOpen = true;
		}
	}

	const blockedCreate = $derived(session.creationBlocked && page.url.pathname.replace(/\/$/, '') === '/vms/create');
	const allowed = $derived(!blockedCreate && canVisit(session.role, page.url.pathname));
	$effect(() => {
		if (!allowed) void goto(resolvePath(session.isAdmin ? '/admin/vms' : '/dashboard'), { replace: true });
	});

	const signedIn = $derived(session.principal !== null);
	const hasRouteError = $derived(page.error !== null);
	const isLoginPage = $derived(page.route.id === '/login' || page.route.id === '/admin/login' || page.route.id === '/account-disabled');
	const isSetupPage = $derived(page.route.id === '/setup');

	// The server refuses everything else, so the shell and its polls go too.
	// The sign-in pages stay: administrators come in through them.
	const blocked = $derived(routeChecked && announcements.maintenance !== null && !session.isAdmin && !isLoginPage && !isSetupPage);
	let wasBlocked = false;
	$effect(() => {
		// The maintenance signed this browser out: ask the server again once it ends.
		if (wasBlocked && !blocked) void session.load();
		wasBlocked = blocked;
	});

	// First-run guard: while the instance reports setup required, every page
	// lands on the wizard; once nothing is needed the wizard hands visitors
	// back to the app. An undecided status (null, fetch failed) never traps.
	$effect(() => {
		const status = setup.status;
		if (status === null) return;
		if (status.required && !isSetupPage) {
			void goto(resolvePath('/setup'), { replace: true });
		} else if (!status.required && !status.needsAdmin && isSetupPage) {
			// Admins land on the dashboard, where the onboarding checklist picks up.
			void goto(resolvePath(session.principal?.isAdmin ? '/admin' : '/dashboard'), { replace: true });
		}
	});

	// A signed-in user never sees either sign-in form: the page sends them to
	// a safe `next` or their home. This also completes a fresh sign-in.
	$effect(() => {
		const principal = session.principal;
		if (principal === null || !isLoginPage) return;
		const next = safeNext(page.url.searchParams.get('next'));
		const home = session.role === 'operator' ? resolvePath('/admin/vms') : resolvePath(principal.isAdmin ? '/admin' : '/dashboard');
		void goto(next && canVisit(session.role, next) ? next : home, { replace: true });
	});
	let shortcutsOpen = $state(false);

	const desktop = new MediaQuery('(min-width: 900px)');
	let sidebarDialog: HTMLDialogElement | null = $state(null);

	$effect(() => {
		if (desktop.current) {
			chrome.closeSidebar();
		} else if (chrome.sidebarOpen) {
			sidebarDialog?.showModal();
		} else {
			sidebarDialog?.close();
		}
	});
</script>

{#if blocked && announcements.maintenance}
	<MaintenanceScreen maintenance={announcements.maintenance} />
{:else if signedIn && !isSetupPage}
	<div class="min-h-screen bg-background text-foreground">
		<a
			href="#main-content"
			class="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-[100] focus:rounded-md focus:bg-primary-solid focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
			data-testid="skip-to-content"
		>
			{m['chrome.skipToContent']()}
		</a>
		<AppHeader />
		<div class="flex min-h-[calc(100dvh-3.5rem)]">
			{#if desktop.current}
				<!-- Hidden, not removed: the sidebar keeps its loaded lists and open groups. -->
				<div class="sticky top-14 flex h-[calc(100dvh-3.5rem)] {chrome.sidebarCollapsed ? 'hidden' : ''}">
					<Sidebar />
				</div>
			{:else}
				<dialog
					bind:this={sidebarDialog}
					id="app-sidebar-drawer"
					onclose={() => chrome.closeSidebar()}
					aria-label={m['chrome.sidebar.ariaLabel']()}
					class="drawer-slide-in-left fixed left-0 top-0 m-0 h-dvh max-h-none w-[260px] max-w-full border-0 p-0"
				>
					<Sidebar />
				</dialog>
			{/if}

			<div class="flex min-w-0 flex-1 flex-col">
				<StatusBanner />
				<AnnouncementBanner />
				<main id="main-content" class="flex-1 px-5 pb-5 pt-7 min-[700px]:px-11 min-[700px]:pt-11">
					<div class="mx-auto {desktop.current && chrome.sidebarCollapsed ? '' : 'max-w-collection'}">
						{#if allowed}
							{#if status.allClustersDown && !isClusterIndependent(page.url.pathname)}
								<ClusterDownOverlay>
									{@render children()}
								</ClusterDownOverlay>
							{:else}
								{@render children()}
							{/if}
						{/if}
					</div>
				</main>
				<footer class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-border px-5 py-3 text-xs text-muted-foreground-subtle min-[700px]:px-11">
					<p>
						<span class="font-medium text-muted-foreground">PVMSS</span>
						<span> - {m['chrome.footer.tagline']()}</span>
						{#if version}<span class="font-mono"> · {version}</span>{/if}
					</p>
					<div class="flex items-center gap-4">
						<MotionToggle />
						<a href={GITHUB_URL} target="_blank" rel="noopener noreferrer" class="hover:text-foreground hover:underline">
							{m['chrome.footer.github']()}<span aria-hidden="true"> ↗</span><span class="sr-only"> {m['chrome.footer.externalLink']()}</span>
						</a>
					</div>
				</footer>
			</div>
		</div>
	</div>
{:else}
	<div class="flex min-h-screen flex-col bg-background text-foreground">
		<a
			href="#main-content"
			class="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-[100] focus:rounded-md focus:bg-primary-solid focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
			data-testid="skip-to-content"
		>
			{m['chrome.skipToContent']()}
		</a>
		<StatusBanner />
		<AnnouncementBanner />
		{#if !isLoginPage}
			<HeaderLite />
		{/if}
		<main
			id="main-content"
			class="flex flex-1 flex-col {isLoginPage ? 'h-full' : 'items-center justify-center p-6'}"
		>
			{#if hasRouteError}
				{@render children()}
			{:else if (!routeChecked || session.loading) && !isPublicPath(page.url.pathname)}
				<p role="status" aria-live="polite" class="text-muted-foreground">{m['common.loading']()}</p>
			{:else if !isPublicPath(page.url.pathname)}
				{#if session.error}
					<div class="flex max-w-md flex-col gap-4">
						<Alert>{session.error}</Alert>
						<Button onclick={() => void session.load()}>{m['common.retry']()}</Button>
					</div>
				{:else}
					<AuthRequired />
				{/if}
			{:else}
				{@render children()}
			{/if}
		</main>
		{#if !isLoginPage}
			<footer class="border-t border-border py-3 text-center text-xs text-muted-foreground-subtle">
				{#if version}PVMSS {version}{/if}
				<div class="mt-1 flex items-center justify-center gap-4">
					<MotionToggle />
					<a href={GITHUB_URL} target="_blank" rel="noopener noreferrer" class="hover:text-foreground hover:underline">
						{m['chrome.footer.github']()}<span aria-hidden="true"> ↗</span><span class="sr-only"> {m['chrome.footer.externalLink']()}</span>
					</a>
				</div>
			</footer>
		{/if}
	</div>
{/if}

{#if signedIn && !blocked}
	<ShortcutsDialog canCreate={!session.restricted} bind:open={shortcutsOpen} onClose={() => (shortcutsOpen = false)} />
	<CommandPalette />
{/if}

<Toaster />

<style>
	dialog::backdrop {
		background-color: rgba(0, 0, 0, 0.4);
	}
</style>
