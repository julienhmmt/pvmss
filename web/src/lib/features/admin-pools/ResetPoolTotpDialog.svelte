<script lang="ts">
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { LOGIN_CODE_PATTERN, totpErrorMessage } from '#lib/features/auth/totp.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { ProxmoxAdmin } from './pool-detail.svelte';

	interface Props {
		username: string;
		onClose: () => void;
		onReset: (admin: ProxmoxAdmin) => Promise<void>;
	}

	let { username, onClose, onReset }: Props = $props();

	let adminUsername = $state('');
	let adminPassword = $state('');
	let adminCode = $state('');
	let saving = $state(false);
	let done = $state(false);
	let error = $state<string | null>(null);

	async function submit(): Promise<void> {
		saving = true;
		error = null;
		try {
			await onReset({ adminUsername, adminPassword, adminCode: adminCode.trim().toLowerCase() });
			adminPassword = '';
			done = true;
		} catch (err) {
			error = totpErrorMessage(err);
		} finally {
			adminCode = '';
			saving = false;
		}
	}
</script>

<Dialog open={true} labelledBy="pool-totp-title" {onClose}>
	<h2 id="pool-totp-title" class="mb-2 text-lg font-semibold">{m['totp.reset.title']({ username })}</h2>
	{#if done}
		<Alert tone="info" class="mb-4">{m['totp.reset.done']()}</Alert>
		<div class="flex justify-end">
			<Button onclick={onClose}>{m['common.close']()}</Button>
		</div>
	{:else}
		<Alert tone="warning" class="mb-4">{m['totp.reset.warning']()}</Alert>
		<form class="space-y-4" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
			{#if error}<Alert>{error}</Alert>{/if}
			<FormField label={m['totp.reset.adminUsername']()} hint={m['totp.reset.adminUsernameHint']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={adminUsername} autocomplete="off" required />
				{/snippet}
			</FormField>
			<FormField label={m['totp.reset.adminPassword']()} required>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} type="password" autocomplete="off" bind:value={adminPassword} required />
				{/snippet}
			</FormField>
			<FormField label={m['totp.reset.adminCode']()}>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={adminCode} pattern={LOGIN_CODE_PATTERN} autocomplete="one-time-code" />
				{/snippet}
			</FormField>
			<div class="flex justify-end gap-2 pt-2">
				<Button variant="secondary" disabled={saving} onclick={onClose}>{m['common.cancel']()}</Button>
				<Button type="submit" loading={saving} data-testid="pool-totp-submit">{m['totp.reset.submit']()}</Button>
			</div>
		</form>
	{/if}
</Dialog>
