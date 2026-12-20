<script lang="ts">
	import RadioCard from '#lib/shared/ui/RadioCard.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import type { LoginForm, LoginMethod } from '#lib/features/auth/login.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		form: LoginForm;
		mode: 'user' | 'admin';
	}

	let { form, mode }: Props = $props();

	const directoryKinds: Record<string, () => string> = {
		ad: m['login.directory.ad'],
		ldap: m['login.directory.ldap']
	};

	const hasDirectory = $derived(form.directoryRealms.length > 0);
	const first: LoginMethod = $derived(mode === 'admin' ? 'local' : 'proxmox');
	const methods = $derived(
		[
			{ value: first, title: mode === 'admin' ? m['login.method.local']() : m['login.method.proxmox'](), hint: mode === 'admin' ? m['login.method.localHint']() : m['login.method.proxmoxHint']() },
			...(hasDirectory ? [{ value: 'directory' as const, title: m['login.method.directory'](), hint: m['login.method.directoryHint']() }] : [])
		] satisfies { value: LoginMethod; title: string; hint: string }[]
	);
	const showPam = $derived(form.method === 'proxmox' && form.proxmoxRealms.some((r) => r.type === 'pam'));
</script>

{#if methods.length > 1}
	<fieldset class="grid gap-2" disabled={form.pveDisabled && mode === 'user'}>
		<legend class="mb-2 text-sm font-medium">{m['login.method.legend']()}</legend>
		{#each methods as method (method.value)}
			<RadioCard value={method.value} name="login-method" size="sm" selected={form.method === method.value} onSelect={(value) => form.setMethod(value as LoginMethod)}>
				{#snippet header()}<span class="text-sm font-medium">{method.title}</span>{/snippet}
				<span class="text-xs text-muted-foreground">{method.hint}</span>
			</RadioCard>
		{/each}
	</fieldset>
{/if}

{#if showPam}
	<fieldset class="grid grid-cols-2 gap-2" disabled={form.pveDisabled}>
		<legend class="mb-2 text-sm font-medium">{m['login.proxmoxKind.legend']()}</legend>
		{#each form.proxmoxRealms as realm (realm.name)}
			<RadioCard value={realm.name} name="login-proxmox-realm" size="sm" selected={form.realm === realm.name} onSelect={(value) => form.selectRealm(value)}>
				{#snippet header()}<span class="text-sm font-medium">{realm.type === 'pam' ? m['login.proxmoxKind.pam']() : m['login.proxmoxKind.pve']()}</span>{/snippet}
				<span class="font-mono text-xs text-muted-foreground">@{realm.name}</span>
			</RadioCard>
		{/each}
	</fieldset>
{/if}

{#if form.method === 'directory'}
	{#if form.directoryRealms.length > 1}
		<FormField label={m['login.directory.pick']()}>
			{#snippet children({ id, describedBy })}
				<Select
					{id}
					{describedBy}
					bind:value={() => form.realm, (value) => form.selectRealm(value)}
					options={form.directoryRealms.map((r) => ({ value: r.name, label: `${r.name} (${directoryKinds[r.type]?.() ?? r.type})` }))}
				/>
			{/snippet}
		</FormField>
	{:else if form.directoryRealms[0]}
		<p class="text-sm text-muted-foreground">
			{m['login.directory.single']({ name: form.directoryRealms[0].name, kind: directoryKinds[form.directoryRealms[0].type]?.() ?? form.directoryRealms[0].type })}
		</p>
	{/if}
{/if}
