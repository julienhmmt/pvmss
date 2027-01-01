<script lang="ts">
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { getVmCreateContext } from './create.svelte';

	const form = getVmCreateContext();
	const network = $derived(form.catalog?.privateNetwork);
	const limit = $derived(form.catalog?.gabarit?.maxNetworkCards ?? 0);
	const count = $derived(form.mode === 'simple' ? 1 : form.nics.length);
	const full = $derived(limit > 0 && count >= limit);
</script>

{#if network}
	<Checkbox
		label={m['privateNetworks.attach']() + ' · ' + network.name + ' (' + network.subnet + ')'}
		hint={full ? m['privateNetworks.limit']() : m['privateNetworks.createHint']()}
		checked={form.privateNetwork}
		disabled={full && !form.privateNetwork}
		onToggle={(checked) => (form.privateNetwork = checked)}
	/>
{/if}
