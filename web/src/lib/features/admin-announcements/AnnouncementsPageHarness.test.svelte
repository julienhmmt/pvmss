<script lang="ts">
	// Test-only: provides the toast context the page reads.
	import { setToastContext } from '#lib/shared/ui/toast.svelte.js';
	import AnnouncementsPage from './AnnouncementsPage.svelte';
	import type { AdminAnnouncementsStore } from './admin-announcements.svelte.js';

	let { store, readOnly = false }: { store: AdminAnnouncementsStore; readOnly?: boolean } = $props();
	setToastContext();
</script>

<AnnouncementsPage {store} {readOnly} />
