<script lang="ts">
	import { page } from '$app/state';
	import VmDetailRoute from '#lib/features/vms/VmDetailRoute.svelte';

	const cluster = $derived(page.params.cluster ?? '');
	const vmid = $derived(Number(page.params.vmid));
</script>

<!-- SvelteKit reuses this page when only the params change (sidebar click
     from one machine to another): key it so the store reloads. -->
{#key `${cluster}/${vmid}`}
	<VmDetailRoute {cluster} {vmid} />
{/key}
