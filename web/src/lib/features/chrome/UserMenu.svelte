<script lang="ts">
	/**
	 * UserMenu - the signed-in account popover in the header: profile link,
	 * language, theme and sign-out. A native popover, so Escape, outside click
	 * and focus order are the platform's. Not `Menu.svelte`: that one only holds
	 * buttons, and this holds a <select> and a segmented group.
	 */
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { accountInitials } from '#lib/shared/initials.js';
	import ChevronDownIcon from '#lib/shared/ui/icons/ChevronDownIcon.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import LanguageSwitcher from './LanguageSwitcher.svelte';
	import ThemeToggle from './ThemeToggle.svelte';

	const session = getSessionContext();
	const name = $derived(session.principal?.displayName || session.principal?.username || '');
	const roleLabel = $derived(
		session.role === 'operator'
			? m['admin.accounts.roleOperator']()
			: session.role === 'auditor'
				? m['admin.accounts.roleAuditor']()
				: session.isAdmin
					? m['chrome.sidebar.adminLabel']()
					: m['chrome.sidebar.accountLabel']()
	);

	let panel: HTMLDivElement | null = $state(null);

	async function handleLogout(): Promise<void> {
		await session.logout();
		await goto(resolve('/login'));
	}
</script>

<button
	type="button"
	popovertarget="user-menu"
	aria-label={`${m['chrome.sidebar.accountLink']({ name })}, ${roleLabel}`}
	class="inline-flex h-10 pointer-coarse:h-11 items-center gap-1.5 rounded-control px-1.5 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
	data-testid="user-menu-button"
>
	<!-- The initials are drawn by CSS: as text they would count as part of the visible label (WCAG 2.5.3). -->
	<span data-initials={accountInitials(name)} class="flex h-8 w-8 items-center justify-center rounded-full bg-muted text-xs font-semibold text-foreground before:content-[attr(data-initials)]" aria-hidden="true"></span>
	<span class="hidden min-w-0 flex-col text-left leading-tight min-[900px]:flex" aria-hidden="true">
		<span class="max-w-36 truncate text-sm font-medium text-foreground">{name}</span>
		<span class="max-w-36 truncate text-xs text-muted-foreground">{roleLabel}</span>
	</span>
	<ChevronDownIcon class="h-3.5 w-3.5" />
</button>

<div
	bind:this={panel}
	id="user-menu"
	popover="auto"
	class="fixed inset-auto top-15 right-3 m-0 w-64 rounded-xl border border-border bg-popover p-1 text-popover-foreground shadow-overlay"
>
	<a
		href={resolve('/profile')}
		class="flex flex-col rounded-control px-2 py-1.5 hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		onclick={() => panel?.hidePopover()}
		data-testid="user-menu-profile"
	>
		<span class="truncate text-sm font-medium">{name}</span>
		<span class="truncate text-xs text-muted-foreground">{roleLabel}</span>
	</a>
	<div class="my-1 flex items-center justify-between gap-2 border-y border-border px-2 py-2" role="group" aria-label={m['chrome.sidebar.preferences']()}>
		<LanguageSwitcher />
		<ThemeToggle />
	</div>
	<button
		type="button"
		class="w-full rounded-control px-2 py-1.5 text-left text-sm text-destructive-soft-foreground hover:bg-destructive/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
		onclick={handleLogout}
		data-testid="user-menu-logout"
	>
		{m['auth.logout']()}
	</button>
</div>
