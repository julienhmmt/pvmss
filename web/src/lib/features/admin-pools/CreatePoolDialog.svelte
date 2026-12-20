<script lang="ts">
	import Select from '#lib/shared/ui/Select.svelte';
	import { get } from '#lib/shared/api/client.js';
	import type { PoolLink } from './pools.svelte';
	import { untrack } from 'svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		open?: boolean;
		cluster: string;
		initialMode?: 'new' | 'link';
		saving: boolean;
		error: string | null;
		onClose: () => void;
		onCreate: (name: string, comment: string, link?: PoolLink) => Promise<void>;
	}

	let { cluster, initialMode = 'new', open = $bindable(false), saving, error, onClose, onCreate }: Props = $props();
	let mode = $state('new');
	let realm = $state('');
	let realms = $state.raw<Record<string, string>>({});
	let users = $state.raw<string[]>([]);
	let register = $state(false);
	let username = $state('');
	let loading = $state(false);
	let failed = $state(false);
	let name = $state('');
	let comment = $state('');

	$effect(() => {
		if (open) {
			untrack(() => {
				mode = initialMode;
				realm = '';
				name = '';
				comment = '';
			});
		}
	});

	$effect(() => {
		if (!open || mode !== 'link') return;
		const selected = realm;
		const abort = new AbortController();
		const init = { signal: abort.signal };
		const url = `/api/v1/admin/pools/candidates?cluster=${encodeURIComponent(cluster)}`;
		username = '';
		register = false;
		users = [];
		loading = true;
		failed = false;
		const load = async () => {
			try {
				if (selected) {
					const ids = await get<string[]>(`${url}&realm=${encodeURIComponent(selected)}`, init);
					if (!abort.signal.aborted) users = ids;
				} else {
					realms = {};
					const options = await get<Record<string, string>>(url, init);
					if (!abort.signal.aborted) realms = options;
				}
			} catch {
				if (!abort.signal.aborted) failed = true;
			} finally {
				if (!abort.signal.aborted) loading = false;
			}
		};
		void load();
		return () => abort.abort();
	});

	async function submit(): Promise<void> {
		if (mode === 'link') {
			if (!realm || !username || loading || failed) return;
			await onCreate('', '', { username: register ? `${username}@${realm}` : username, register });
		} else {
			await onCreate(name, comment);
		}
	}
</script>

<Dialog bind:open placement="side" size="md" labelledBy="create-pool-title" {onClose}>
	<h2 id="create-pool-title" class="mb-4 text-lg font-semibold">{mode === 'link' ? m['admin.pools.grant']() : m['admin.pools.createTitle']()}</h2>
	<form class="space-y-4" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
		<FormField label={m['admin.pools.source']()}>
			{#snippet children({ id })}
				<Select {id} bind:value={mode} disabled={saving} options={[
					{ value: 'new', label: m['admin.pools.createTitle']() },
					{ value: 'link', label: m['admin.pools.grant']() }
				]} />
			{/snippet}
		</FormField>
		{#if mode === 'link'}
			<FormField label={m['admin.pools.realm']()} required>
				{#snippet children({ id })}
					<Select {id} required bind:value={realm} disabled={saving} placeholder={m['admin.pools.realm']()} options={Object.keys(realms).sort()} />
				{/snippet}
			</FormField>
			{#if realm && realms[realm] !== 'pve'}
				<div>
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" aria-describedby="register-hint" disabled={saving} bind:checked={register} onchange={() => (username = '')} />
						{m['admin.pools.register']()}
					</label>
					<p id="register-hint" class="mt-1 pl-6 text-xs text-muted-foreground">{m['admin.pools.registerHint']()}</p>
				</div>
			{/if}
			{#if loading}
				<p role="status">{m['common.loading']()}</p>
			{:else if realm && !failed}
				<FormField required label={register ? m['admin.pools.external']() : m['admin.pools.existing']()} hint={m['admin.pools.linkHint']()}>
					{#snippet children({ id, describedBy })}
						{#if register}
							<TextField {id} {describedBy} required bind:value={username} autocomplete="off" />
						{:else}
							<Select {id} {describedBy} required bind:value={username} placeholder={m['admin.pools.existing']()} options={users} />
						{/if}
					{/snippet}
				</FormField>
			{/if}
			{#if failed || error}
				<p role="alert" class="text-sm text-destructive">{failed ? m['admin.pools.loadError']() : error}</p>
			{/if}
		{:else}
			<FormField
				label={m['admin.pools.userName']()}
				required
				hint={m['admin.pools.nameHint']()}
				error={error}
			>
				{#snippet children({ id, describedBy, invalid })}
					<TextField
						{id}
						{describedBy}
						{invalid}
						type="text"
						pattern="[a-z0-9]+(-[a-z0-9]+)*"
						maxLength={32}
						required
						autocomplete="off"
						bind:value={name}
					/>
				{/snippet}
			</FormField>
			<FormField label={m['admin.pools.comment']()}>
				{#snippet children({ id, describedBy, invalid })}
					<TextField {id} {describedBy} {invalid} type="text" bind:value={comment} />
				{/snippet}
			</FormField>
		{/if}
		<div class="flex justify-end gap-2 pt-2">
			<Button variant="secondary" onclick={onClose}>{m['common.cancel']()}</Button>
			<Button type="submit" disabled={saving || (mode === 'link' && (loading || failed || !username))}>
				{saving ? m['common.creating']() : mode === 'link' ? m['admin.pools.grant']() : m['admin.pools.createPool']()}
			</Button>
		</div>
	</form>
</Dialog>
