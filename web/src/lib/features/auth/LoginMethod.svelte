<script lang="ts">
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import type { LoginForm } from '#lib/features/auth/login.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		form: LoginForm;
		mode: 'user' | 'admin';
	}

	interface Choice {
		key: string;
		title: string;
		hint: string;
		selected: boolean;
		pick: () => void;
	}

	let { form, mode }: Props = $props();

	const directoryKinds: Record<string, () => string> = {
		ad: m['login.directory.ad'],
		ldap: m['login.directory.ldap']
	};

	const single = $derived(form.directoryRealms.length === 1 ? form.directoryRealms[0] : undefined);

	function directoryHint(): string {
		if (!single) return mode === 'admin' ? m['login.admin.directoryHint']() : m['login.method.directoryHint']();
		const params = { name: single.name, kind: directoryKinds[single.type]?.() ?? single.type };
		return mode === 'admin' ? m['login.admin.directorySingleHint'](params) : m['login.method.directorySingleHint'](params);
	}

	const choices: Choice[] = $derived.by(() => {
		const list: Choice[] = [];
		if (mode === 'admin') {
			list.push({ key: 'local', title: m['login.method.local'](), hint: m['login.method.localHint'](), selected: form.method === 'local', pick: () => form.setMethod('local') });
		} else {
			for (const realm of form.proxmoxRealms) {
				const pam = realm.type === 'pam';
				list.push({
					key: realm.name,
					title: pam ? m['login.method.pam']() : m['login.method.proxmox'](),
					hint: pam ? m['login.method.pamHint']() : m['login.method.proxmoxHint'](),
					selected: form.method === 'proxmox' && form.realm === realm.name,
					pick: () => {
						form.setMethod('proxmox');
						form.selectRealm(realm.name);
					}
				});
			}
		}
		if (form.directoryRealms.length > 0) {
			list.push({
				key: 'directory',
				title: m['login.method.directory'](),
				hint: directoryHint(),
				selected: form.method === 'directory',
				pick: () => form.setMethod('directory')
			});
		}
		return list;
	});

	const current = $derived(choices.find((c) => c.selected));
</script>

{#if choices.length > 1}
	<fieldset class="grid gap-2" disabled={form.pveDisabled && mode === 'user'}>
		<legend class="mb-2 text-sm font-medium">{m['login.method.legend']()}</legend>
		<div class="grid gap-1 rounded-control bg-muted p-1" style="grid-template-columns: repeat({choices.length}, minmax(0, 1fr))">
			{#each choices as choice (choice.key)}
				<label
					class="relative flex min-h-9 cursor-pointer items-center justify-center rounded-[0.3rem] px-2 text-center text-sm font-medium transition-colors duration-150
						{choice.selected ? 'bg-card text-foreground shadow-card ring-1 ring-border' : 'text-muted-foreground hover:text-foreground'}
						focus-within:ring-[3px] focus-within:ring-ring has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60"
				>
					<input type="radio" name="login-method" class="sr-only" checked={choice.selected} onchange={choice.pick} />
					{choice.title}
				</label>
			{/each}
		</div>
		{#if current}
			<p class="text-xs leading-5 text-muted-foreground" aria-live="polite">
				{current.hint}
			</p>
		{/if}
	</fieldset>
{/if}

{#if form.method === 'directory' && form.directoryRealms.length > 1}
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
{/if}
