<script lang="ts">
	import { onMount } from 'svelte';
	import { AdminAnnouncementsStore } from '#lib/features/admin-announcements/admin-announcements.svelte.js';
	import AnnouncementsPage from '#lib/features/admin-announcements/AnnouncementsPage.svelte';
	import { getAnnouncementsContext } from '#lib/features/announcements/announcements.svelte.js';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	const store = new AdminAnnouncementsStore();
	const announcements = getAnnouncementsContext();
	const session = getSessionContext();

	onMount(() => void store.load());
</script>

<svelte:head>
	<title>{m['chrome.adminNav.announcements']()} - PVMSS</title>
</svelte:head>

<AnnouncementsPage {store} readOnly={session.restricted} onChanged={() => void announcements.refresh()} />
