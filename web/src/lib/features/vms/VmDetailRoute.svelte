<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { setVmDetailContext } from '#lib/features/vms/detail.svelte.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';
	import VmDetail from '#lib/features/vms/VmDetail.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	// Remounted per machine by the route (keyed on cluster + vmid), so the
	// store below is created once for one machine.
	let { cluster, vmid }: { cluster: string; vmid: number } = $props();

	// svelte-ignore state_referenced_locally
	const store = setVmDetailContext(cluster, vmid);
	const toast = getToastContext();

	$effect(() => {
		if (store.deleted) {
			void goto(resolve('/vms'));
		}
	});

	$effect(() => {
		if (store.gone) {
			toast.info(m['vms.detail.goneRedirect']());
			void goto(resolve('/vms'));
		}
	});

	onMount(() => {
		// The projection can be ~30s stale (VM just stopped from the console):
		// overlay the live status once loaded.
		void store.load().then(() => store.refreshLiveStatus());
		return onVisibleRefresh(() => void store.refreshIfStale());
	});
</script>

<svelte:head>
	<title>{m['vms.detail.title']({ name: store.entity?.name || `VM ${vmid}` })}</title>
</svelte:head>

<section class="w-full">
	<VmDetail />
</section>
