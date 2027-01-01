<script lang="ts">
	// Test-only: provides the contexts AnnouncementBanner reads.
	import { onMount } from 'svelte';
	import { setSessionContext } from '#lib/features/auth/session.svelte.js';
	import type { Principal } from '#lib/features/auth/login.svelte.js';
	import AnnouncementBanner from './AnnouncementBanner.svelte';
	import { setAnnouncementsContext, type ActiveAnnouncements } from './announcements.svelte.js';

	let { active, principal }: { active: ActiveAnnouncements; principal: Principal | null } = $props();

	const session = setSessionContext();
	const announcements = setAnnouncementsContext(() => Promise.resolve(active));
	onMount(() => {
		session.principal = principal;
		void announcements.refresh();
	});
</script>

<AnnouncementBanner />
