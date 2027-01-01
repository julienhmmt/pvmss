<script lang="ts">
	import { onMount } from 'svelte';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { del, get, post, put } from '#lib/shared/api/client.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Settings {
		enabled: boolean;
		onDemand?: boolean;
		pending?: boolean;
		pendingVNet?: string;
		blocked?: boolean;
		zone?: string;
		vnets?: string[] | null;
		claims?: { vnet: string; pool: string; name: string }[] | null;
		name?: string;
		subnet?: string;
		addresses?: Record<string, string>;
	}

	let { cluster, onChange }: { cluster?: string; onChange?: () => Promise<void> } = $props();
	const session = getSessionContext();
	const path = $derived(cluster ? '/api/v1/admin/private-networks?cluster=' + encodeURIComponent(cluster) : '/api/v1/private-networks');
	const command = '(set -e; pvesh create /cluster/sdn/zones --type simple --zone pvpriv --nodes "$(hostname -s)"; for n in 1 2 3 4; do pvesh create /cluster/sdn/vnets --zone pvpriv --vnet "pvpriv$n"; done; pvesh set /cluster/sdn --release-lock 1)';
	let settings = $state.raw<Settings>();
	let mode = $state('prepared');
	let guard = $state(false);
	let zone = $state('pvpriv');
	let name = $state('');
	let subnet = $state('10.77.0.0/24');
	let failed = $state(false);
	let busy = $state(false);
	let confirm = $state(false);

	function owner(vnet: string): string {
		const claim = settings?.claims?.find((item) => item.vnet === vnet);
		return claim ? claim.pool + ' / ' + claim.name : m['privateNetworks.free']();
	}

	onMount(() => {
		void get<Settings>(path).then((value) => {
			settings = value;
			mode = value.onDemand ? 'demand' : 'prepared';
			if (value.zone) zone = value.zone;
		}).catch(() => { failed = true; });
	});

	async function save(): Promise<void> {
		if (busy || !settings) return;
		confirm = false;
		busy = true;
		failed = false;
		try {
			if (cluster) {
				settings = await put<Settings>(path, settings.pending
					? { recover: true, confirmed: true }
					: { enabled: !settings.enabled, zone, confirmed: !settings.enabled,
						onDemand: mode === 'demand', guardConfirmed: guard });
				guard = false;
				await onChange?.();
			} else {
				settings = settings.name ? await del<Settings>(path) : await post<Settings>(path, { name, subnet });
				name = '';
			}
		} catch {
			failed = true;
			settings = await get<Settings>(path).catch(() => settings);
		} finally {
			busy = false;
		}
	}
</script>

{#if cluster || settings?.enabled || settings?.name}
	<section class="mt-8 grid gap-3" aria-labelledby="private-title">
		<h2 id="private-title" class="text-lg font-semibold">{m['privateNetworks.title']()}</h2>
		<p class="text-sm text-muted-foreground">{m['privateNetworks.info']()}</p>
		{#if !cluster && settings?.onDemand && !settings.pending}
			<Alert tone="warning">{m['privateNetworks.applyHint']()}</Alert>
		{/if}
		{#if failed}
			<Alert tone="error" role="alert">{m['privateNetworks.error']()}</Alert>
		{/if}
		{#if settings?.pending}
			<Alert tone="warning">{m['privateNetworks.pending']()} {settings.pendingVNet ?? ''}</Alert>
			{#if cluster && session.role === 'admin'}
				<div><Button loading={busy} onclick={() => (confirm = true)}>{m['privateNetworks.recover']()}</Button></div>
			{/if}
		{:else if settings && cluster}
			{#if settings.blocked}
				<Alert tone="error" role="alert">{m['privateNetworks.blocked']()}</Alert>
			{/if}
			<p>{settings.enabled ? m['common.enabled']() : m['common.disabled']()} {settings.zone || ''}</p>
			{#if settings.enabled}
				<p>{settings.onDemand ? m['privateNetworks.demand']() : m['privateNetworks.prepared']()}</p>
			{/if}
			{#each settings.vnets ?? [] as vnet (vnet)}
				<p class="text-sm"><code>{vnet}</code> · {owner(vnet)}</p>
			{/each}
			{#if session.role === 'admin'}
				{#if !settings.enabled}
					<FormField label={m['privateNetworks.mode']()}>
						{#snippet children({ id })}
							<Select {id} value={mode} onchange={(e: Event & { currentTarget: HTMLSelectElement }) => {
								mode = e.currentTarget.value;
								guard = false;
							}} disabled={!!settings?.claims?.length} options={[
								{ value: 'prepared', label: m['privateNetworks.prepared']() },
								{ value: 'demand', label: m['privateNetworks.demand']() }
							]} />
						{/snippet}
					</FormField>
					{#if mode === 'demand'}
						<Alert tone="warning">{m['privateNetworks.demandHint']()}</Alert>
						<Checkbox variant="warning" bind:checked={guard} label={m['privateNetworks.guard']()} />
					{:else if !settings.zone}
						<details>
							<summary>{m['privateNetworks.prepare']()}</summary>
							<Alert tone="warning">{m['privateNetworks.warning']()}</Alert>
							<pre class="mt-2 whitespace-pre-wrap break-all rounded bg-muted p-3 text-sm">{command}</pre>
						</details>
					{/if}
					<FormField label={m['privateNetworks.zone']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} bind:value={zone} disabled={!!settings?.zone} />
						{/snippet}
					</FormField>
				{/if}
				<div><Button variant="secondary" loading={busy} disabled={!settings.enabled && mode === 'demand' && !guard} onclick={() => (confirm = true)}>
					{settings.enabled ? m['privateNetworks.disable']() : m['privateNetworks.enable']()}
				</Button></div>
			{/if}
		{:else if settings?.name}
			<p class="font-medium">{settings.name} · <code>{settings.subnet}</code></p>
			<p class="text-sm text-muted-foreground">{m['privateNetworks.next']()}</p>
			{#if settings.addresses}
				<h3 class="font-medium">{m['privateNetworks.usage']()}</h3>
				<dl class="grid max-w-md grid-cols-2 gap-2 text-sm">
					{#each Object.entries(settings.addresses) as [id, address] (id)}
						<dt>VM {id}</dt><dd class="font-mono">{address}</dd>
					{/each}
				</dl>
			{/if}
			<div><Button variant="secondary" loading={busy} onclick={() => (confirm = true)}>{m['privateNetworks.release']()}</Button></div>
		{:else if settings?.enabled && !session.creationBlocked}
			<FormField label={m['common.name']()}>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={name} />
				{/snippet}
			</FormField>
			<FormField label={m['privateNetworks.subnet']()} hint={m['privateNetworks.subnetHint']()}>
				{#snippet children({ id, describedBy })}
					<TextField {id} {describedBy} bind:value={subnet} />
				{/snippet}
			</FormField>
			<div><Button loading={busy} disabled={!name.trim() || !subnet.trim()} onclick={() => void save()}>{m['privateNetworks.claim']()}</Button></div>
		{/if}
	</section>
	<ConfirmDialog open={confirm} title={m['privateNetworks.title']()}
		message={settings?.pending ? m['privateNetworks.recoverHint']() : cluster ? (settings?.enabled ? m['privateNetworks.disable']() : m['privateNetworks.warning']()) : m['privateNetworks.release']()}
		confirmLabel={m['common.confirm']()} cancelLabel={m['common.cancel']()}
		onConfirm={() => void save()} onClose={() => (confirm = false)} />
{/if}
