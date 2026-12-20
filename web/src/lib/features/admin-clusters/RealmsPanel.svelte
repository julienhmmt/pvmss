<script lang="ts">
	/** One cluster's sign-in realms. The parent keys it by cluster, so state never crosses clusters. */
	import { onMount } from 'svelte';
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import { formatDate } from '#lib/shared/format-date.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { approveGrant, fetchGrants, fetchRealms, requireReview, switchRealm, type GrantStatus, type Realm, type RealmGrant, type RealmList } from './realms.js';

	let { cluster }: { cluster: string } = $props();

	type Pending = { kind: 'disable' | 'review'; realm: Realm } | { kind: 'approve'; grant: RealmGrant };

	const STATUS: Record<GrantStatus, { tone: 'ok' | 'error' | 'off'; label: () => string }> = {
		approved: { tone: 'ok', label: m['admin.realms.grant.approved'] },
		pending: { tone: 'off', label: m['admin.realms.grant.pending'] },
		orphaned: { tone: 'error', label: m['admin.realms.grant.orphaned'] },
		account_disabled: { tone: 'error', label: m['admin.realms.grant.accountDisabled'] },
		unverifiable: { tone: 'off', label: m['admin.realms.grant.unverifiable'] }
	};

	let list = $state.raw<RealmList | null>(null);
	let grants = $state.raw<RealmGrant[]>([]);
	let reviewing = $state.raw<string | null>(null);
	let pending = $state.raw<Pending | null>(null);
	let busy = $state.raw(false);
	let error = $state.raw<string | null>(null);

	function fail(err: unknown): void {
		error = err instanceof ApiRequestError ? err.message : m['admin.clusters.operationFailed']();
	}

	async function load(): Promise<void> {
		busy = true;
		error = null;
		try {
			list = await fetchRealms(cluster);
			if (reviewing !== null) grants = await fetchGrants(cluster, reviewing);
		} catch (err: unknown) {
			fail(err);
		} finally {
			busy = false;
		}
	}

	onMount(() => void load());

	async function run(action: () => Promise<unknown>): Promise<void> {
		busy = true;
		error = null;
		try {
			await action();
			pending = null;
			await load();
		} catch (err: unknown) {
			fail(err);
		} finally {
			busy = false;
		}
	}

	function confirm(): void {
		const current = pending;
		if (!current) return;
		if (current.kind === 'approve') {
			const realm = reviewing;
			if (realm !== null) void run(() => approveGrant(cluster, realm, current.grant.pool));
		} else if (current.kind === 'disable') void run(() => switchRealm(cluster, current.realm.name, false));
		else void run(() => requireReview(cluster, current.realm.name));
	}

	function openReview(name: string): void {
		reviewing = name;
		grants = [];
		void load();
	}

	const vmCount = (n: number) => (n < 0 ? '?' : String(n));

	const dialog = $derived.by(() => {
		if (!pending) return { title: '', message: '', label: '' };
		if (pending.kind === 'approve') {
			const { username, pool } = pending.grant;
			return { title: m['admin.realms.approve'](), message: m['admin.realms.approveMessage']({ username, pool }), label: m['admin.realms.confirmOwnership']() };
		}
		const { name, users, sessions, vms } = pending.realm;
		const values = { name, users: String(users), sessions: String(sessions), vms: vmCount(vms) };
		return pending.kind === 'disable'
			? { title: m['admin.realms.disableTitle']({ name }), message: m['admin.realms.disableMessage'](values), label: m['admin.realms.disable']() }
			: { title: m['admin.realms.reviewTitle']({ name }), message: m['admin.realms.reviewMessage'](values), label: m['admin.realms.requireReview']() };
	});
</script>

<div class="space-y-6">
	{#if list?.migrationPending}<Alert>{m['admin.realms.migrationPending']()}</Alert>{/if}
	{#if list?.discoveryFailed}<Alert>{m['admin.realms.discoveryFailed']()}</Alert>{/if}
	{#if error && !pending}<Alert>{error}</Alert>{/if}

	<Card pad="none" title={m['admin.realms.tab']()} titleId="cluster-realms-section">
		{#snippet actions()}
			<Button variant="secondary" size="sm" loading={busy} onclick={() => void load()}>{m['common.refresh']()}</Button>
		{/snippet}
		<p class="px-5 pt-4 text-sm text-muted-foreground">{m['admin.realms.help']()}</p>
		<div class="overflow-x-auto">
			<table class="pv-table pv-responsive-table">
				<caption class="sr-only">{m['admin.realms.tab']()}</caption>
				<thead><tr>
					<th class="font-medium">{m['common.name']()}</th><th class="font-medium">{m['admin.realms.type']()}</th><th class="font-medium">{m['common.status']()}</th><th class="font-medium">{m['admin.realms.users']()}</th><th class="text-right font-medium">{m['admin.realms.actions']()}</th>
				</tr></thead>
				<tbody>
					{#each list?.realms ?? [] as realm (realm.name)}
						<tr data-testid="realm-{realm.name}">
							<td class="font-mono font-medium" data-label={m['common.name']()}>{realm.name}</td>
							<td class="font-mono" data-label={m['admin.realms.type']()}>{realm.type}</td>
							<td data-label={m['common.status']()}>
								<Pill
									tone={realm.unavailable ? 'error' : realm.enabled ? 'ok' : 'off'}
									label={realm.locked ? m['admin.realms.alwaysOn']() : realm.unavailable ? m['admin.realms.unavailable']() : realm.enabled ? m['admin.realms.enabled']() : m['admin.realms.disabled']()}
								/>
							</td>
							<td class="font-mono tabular-nums" data-label={m['admin.realms.users']()}>{realm.users}</td>
							<td class="text-right" data-label={m['admin.realms.actions']()}>
								{#if !realm.locked}
									<div class="flex flex-wrap justify-end gap-2">
										{#if !realm.unavailable}
											<Button variant="secondary" size="sm" disabled={busy} onclick={() => (realm.enabled ? (pending = { kind: 'disable', realm }) : void run(() => switchRealm(cluster, realm.name, true)))}>
												{realm.enabled ? m['admin.realms.disable']() : m['admin.realms.enable']()}
											</Button>
										{/if}
										<Button variant="secondary" size="sm" disabled={busy} onclick={() => (pending = { kind: 'review', realm })}>{m['admin.realms.requireReview']()}</Button>
										<Button variant="secondary" size="sm" disabled={busy} onclick={() => openReview(realm.name)}>{m['admin.realms.reviewGrants']()}</Button>
									</div>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</Card>

	{#if reviewing !== null}
		<Card pad="none" title={m['admin.realms.grantsTitle']({ name: reviewing })} titleId="cluster-realm-grants-section">
			{#if grants.length === 0}
				<p class="px-5 py-4 text-sm text-muted-foreground">{m['admin.realms.noGrants']()}</p>
			{:else}
				<div class="overflow-x-auto">
					<table class="pv-table pv-responsive-table">
						<caption class="sr-only">{m['admin.realms.grantsTitle']({ name: reviewing })}</caption>
						<thead><tr>
							<th class="font-medium">{m['admin.realms.username']()}</th><th class="font-medium">{m['admin.realms.pool']()}</th><th class="font-medium">{m['admin.realms.vms']()}</th><th class="font-medium">{m['admin.realms.grantedAt']()}</th><th class="font-medium">{m['common.status']()}</th><th class="text-right font-medium">{m['admin.realms.actions']()}</th>
						</tr></thead>
						<tbody>
							{#each grants as grant (grant.pool)}
								<tr data-testid="grant-{grant.pool}">
									<td class="font-mono" data-label={m['admin.realms.username']()}>{grant.username}</td>
									<td class="font-mono" data-label={m['admin.realms.pool']()}>{grant.pool}</td>
									<td class="font-mono tabular-nums" data-label={m['admin.realms.vms']()}>{vmCount(grant.vms)}</td>
									<td class="font-mono" data-label={m['admin.realms.grantedAt']()}>{formatDate(grant.grantedAt)}</td>
									<td data-label={m['common.status']()}><Pill tone={STATUS[grant.status].tone} label={STATUS[grant.status].label()} /></td>
									<td class="text-right" data-label={m['admin.realms.actions']()}>
										{#if grant.status === 'pending'}
											<Button variant="secondary" size="sm" disabled={busy} onclick={() => (pending = { kind: 'approve', grant })}>{m['admin.realms.approve']()}</Button>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</Card>
	{/if}
</div>

<ConfirmDialog
	open={pending !== null}
	title={dialog.title}
	message={dialog.message}
	confirmLabel={dialog.label}
	cancelLabel={m['common.cancel']()}
	tone={pending?.kind === 'approve' ? 'primary' : 'destructive'}
	confirming={busy}
	{error}
	testId="realm-confirm"
	onConfirm={confirm}
	onClose={() => {
		pending = null;
		error = null;
	}}
/>
