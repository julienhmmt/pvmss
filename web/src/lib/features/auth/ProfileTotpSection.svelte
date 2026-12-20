<script lang="ts">
	import { onMount } from 'svelte';
	import { get, post } from '#lib/shared/api/client.js';
	import { getSessionContext } from './session.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import TotpSetupFields from './TotpSetupFields.svelte';
	import RecoveryKeys from './RecoveryKeys.svelte';
	import { LOGIN_CODE_PATTERN, newTotpSecret, totpErrorMessage } from './totp.js';

	const session = getSessionContext();
	const toast = getToastContext();

	let secret = $state('');
	let password = $state('');
	let code = $state('');
	let saving = $state(false);
	let error = $state<string | null>(null);
	// null while loading: offering the setup before knowing would flash it.
	let enabled = $state<boolean | null>(null);
	let regenerating = $state(false);
	let recoveryKeys = $state<string[]>([]);

	onMount(async () => {
		if (session.principal?.provider !== 'pve') return;
		try {
			enabled = (await get<{ enabled: boolean }>('/api/v1/auth/totp')).enabled;
		} catch {
			// Unknown state: keep the setup reachable, Proxmox refuses a duplicate.
			enabled = false;
		}
	});

	function close(): void {
		secret = '';
		password = '';
		code = '';
		error = null;
		regenerating = false;
	}

	async function regenerate(): Promise<void> {
		saving = true;
		error = null;
		try {
			const added = await post<{ recoveryKeys: string[] }>('/api/v1/auth/totp/recovery', {
				password,
				code: code.trim().toLowerCase()
			});
			recoveryKeys = added.recoveryKeys;
			close();
		} catch (err) {
			error = totpErrorMessage(err);
			code = '';
		} finally {
			saving = false;
		}
	}

	async function submit(): Promise<void> {
		saving = true;
		error = null;
		try {
			const added = await post<{ recoveryKeys: string[] }>('/api/v1/auth/totp', { password, secret, code });
			recoveryKeys = added.recoveryKeys;
			close();
			enabled = true;
			toast.success(m['totp.setup.done']());
		} catch (err) {
			error = totpErrorMessage(err);
			code = '';
		} finally {
			saving = false;
		}
	}
</script>

{#if session.principal?.provider === 'pve'}
	<Card pad="none" class="mt-6" aria-labelledby="profile-totp-heading" data-testid="profile-totp-section">
		<div class="px-6 py-5">
			<h2 id="profile-totp-heading" class="font-medium">{m['totp.setup.heading']()}</h2>
			{#if enabled}
				<p class="mt-1 text-sm text-muted-foreground" data-testid="profile-totp-enabled">{m['totp.setup.enabled']()}</p>
			{:else if enabled === false}
				<p class="mt-1 text-sm text-muted-foreground">{m['totp.setup.body']()}</p>
			{/if}
			{#if recoveryKeys.length > 0}
				<div class="mt-4 sm:max-w-md">
					<RecoveryKeys keys={recoveryKeys} />
					<Button class="mt-4" variant="secondary" onclick={() => (recoveryKeys = [])}>{m['totp.recovery.saved']()}</Button>
				</div>
			{:else if regenerating}
				<form class="mt-4 grid gap-4 sm:max-w-md" onsubmit={(event) => { event.preventDefault(); void regenerate(); }}>
					<Alert tone="warning">{m['totp.recovery.replaces']()}</Alert>
					<FormField label={m['account.password.current']()} required>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="password" autocomplete="current-password" bind:value={password} required />
						{/snippet}
					</FormField>
					<FormField label={m['login.totpOrRecovery']()} required>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} bind:value={code} autocomplete="one-time-code" pattern={LOGIN_CODE_PATTERN} required />
						{/snippet}
					</FormField>
					{#if error}<Alert>{error}</Alert>{/if}
					<div class="flex gap-2">
						<Button type="submit" loading={saving}>{m['totp.recovery.generate']()}</Button>
						<Button type="button" variant="secondary" disabled={saving} onclick={close}>{m['common.cancel']()}</Button>
					</div>
				</form>
			{:else if enabled}
				<Button class="mt-4" variant="secondary" onclick={() => (regenerating = true)} data-testid="profile-recovery-start">
					{m['totp.recovery.generate']()}
				</Button>
			{:else if secret}
				<form class="mt-4 grid gap-4 sm:max-w-md" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
					<TotpSetupFields account={session.principal.username} {secret} bind:code disabled={saving} />
					<FormField label={m['account.password.current']()} required>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="password" autocomplete="current-password" bind:value={password} required />
						{/snippet}
					</FormField>
					{#if error}<Alert>{error}</Alert>{/if}
					<div class="flex gap-2">
						<Button type="submit" loading={saving}>{m['totp.setup.submit']()}</Button>
						<Button type="button" variant="secondary" disabled={saving} onclick={close}>{m['common.cancel']()}</Button>
					</div>
				</form>
			{:else if enabled === false}
				<Button class="mt-4" variant="secondary" onclick={() => (secret = newTotpSecret())} data-testid="profile-totp-start">
					{m['totp.setup.start']()}
				</Button>
			{/if}
		</div>
	</Card>
{/if}
