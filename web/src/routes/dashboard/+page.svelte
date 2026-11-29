<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { UserDashboardStore } from '#lib/features/user-dashboard/dashboard.svelte.js';
	import UserDashboardPage from '#lib/features/user-dashboard/UserDashboardPage.svelte';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';
	import { m } from '#lib/paraglide/messages.js';

	const session = getSessionContext();
	const store = new UserDashboardStore();

	// Admins own no machines: their home is the admin dashboard.
	onMount(() => {
		if (session.isAdmin) {
			void goto(resolve('/admin'), { replaceState: true });
			return;
		}
		void store.load();
		return onVisibleRefresh(() => void store.refreshIfStale());
	});
</script>

<svelte:head>
	<title>{m['dashboard.pageTitle']()}</title>
</svelte:head>

{#if !session.isAdmin}
	<UserDashboardPage {store} />
{/if}
