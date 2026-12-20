<script lang="ts">
	import { encode } from 'uqr';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { totpUri } from './totp.js';

	interface Props {
		account: string;
		secret: string;
		code: string;
		disabled?: boolean;
	}

	let { account, secret, code = $bindable(), disabled = false }: Props = $props();

	const qr = $derived(encode(totpUri(account, secret), { border: 2 }));
	const path = $derived(
		qr.data.flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : ''))).join('')
	);
</script>

<p class="text-sm text-muted-foreground">{m['totp.setup.instructions']()}</p>
<!-- Scanners need dark on light in both themes. -->
<svg viewBox="0 0 {qr.size} {qr.size}" class="mx-auto h-48 w-48 rounded-md bg-white" role="img" aria-label={m['totp.setup.qrLabel']()}>
	<path d={path} fill="black" />
</svg>
<p class="text-center text-xs text-muted-foreground">
	{m['totp.setup.manual']()}
	<code class="mt-1 block break-all font-mono text-sm text-foreground" data-testid="totp-secret">{secret}</code>
</p>
<FormField label={m['login.totp']()} required>
	{#snippet children({ id, describedBy })}
		<TextField
			{id}
			{describedBy}
			bind:value={code}
			autocomplete="one-time-code"
			inputmode="numeric"
			pattern={'[0-9]{6,8}'}
			{disabled}
			required
		/>
	{/snippet}
</FormField>
