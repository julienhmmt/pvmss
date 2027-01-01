<script lang="ts">
	import { onMount } from 'svelte';
	import { get, put } from '#lib/shared/api/client.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Preferences {
		address: string;
		quota: boolean;
		snapshot: boolean;
	}

	const path = '/api/v1/profile/email';
	let stored = $state.raw<Preferences>();
	let address = $derived(stored?.address ?? '');
	let quota = $derived(stored?.quota ?? true);
	let snapshot = $derived(stored?.snapshot ?? true);
	let saving = $state(false);
	let saved = $state(false);
	let error = $state('');
	const dirty = $derived(address !== stored?.address || quota !== stored?.quota || snapshot !== stored?.snapshot);

	onMount(() => {
		void get<Preferences>(path)
			.then((data) => { stored = data; })
			.catch(() => { error = m['profile.email.load'](); });
	});

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (saving || !dirty) return;
		saving = true;
		saved = false;
		error = '';
		try {
			stored = await put<Preferences>(path, { address: address.trim(), quota, snapshot });
			saved = true;
		} catch {
			error = m['profile.email.error']();
		} finally {
			saving = false;
		}
	}
</script>

<Card pad="lg" class="mt-6" title={m['profile.email.title']()} description={m['profile.email.description']()}>
	{#if stored}
		<form onsubmit={save}>
			<fieldset disabled={saving} class="grid max-w-xl gap-4">
				<FormField label={m['profile.email.address']()} hint={m['profile.email.hint']()} optional>
					{#snippet children({ id, describedBy })}
						<TextField {id} {describedBy} type="email" autocomplete="off" maxLength={254} bind:value={address} />
					{/snippet}
				</FormField>
				<Checkbox label={m['admin.webhook.event.quotaDecided']()} bind:checked={quota} />
				<Checkbox label={m['admin.webhook.event.snapshotFailed']()} bind:checked={snapshot} />
				<div class="flex items-center gap-3">
					<Button type="submit" loading={saving} disabled={!dirty}>{m['common.save']()}</Button>
					{#if saved && !dirty}<span role="status">{m['profile.email.saved']()}</span>{/if}
				</div>
			</fieldset>
		</form>
	{/if}
	{#if error}<Alert>{error}</Alert>{/if}
</Card>
