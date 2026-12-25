<script lang="ts">
	/** The user name, password and SSH key inputs, shared by the create wizards
	 *  and the login dialog of an existing machine. */
	import type { LoginErrors } from './cloud-init-login';
	import { m } from '#lib/paraglide/messages.js';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Textarea from '#lib/shared/ui/Textarea.svelte';

	interface Props {
		user: string;
		password: string;
		sshKeys: string;
		errors: LoginErrors;
		passwordHint?: string;
		sshKeysHint?: string;
	}

	let {
		user = $bindable(),
		password = $bindable(),
		sshKeys = $bindable(),
		errors,
		passwordHint = m['vms.create.login.passwordHint'](),
		sshKeysHint = m['vms.create.login.sshKeysHint']()
	}: Props = $props();
</script>

<FormField label={m['vms.create.login.user']()} hint={m['vms.create.login.userHint']()} error={errors.user}>
	{#snippet children({ id, describedBy, invalid })}
		<TextField {id} {describedBy} {invalid} bind:value={user} maxLength={32} autocomplete="off" autocapitalize="none" spellcheck={false} />
	{/snippet}
</FormField>
<FormField label={m['vms.create.login.password']()} hint={passwordHint} error={errors.password}>
	{#snippet children({ id, describedBy, invalid })}
		<TextField {id} {describedBy} {invalid} type="password" reveal bind:value={password} maxLength={128} autocomplete="new-password" />
	{/snippet}
</FormField>
<FormField label={m['vms.create.login.sshKeys']()} optional hint={sshKeysHint} error={errors.sshKeys}>
	{#snippet children({ id, describedBy, invalid })}
		<Textarea {id} {describedBy} {invalid} mono rows={3} bind:value={sshKeys} placeholder="ssh-ed25519 AAAA..." autocomplete="off" spellcheck={false} />
	{/snippet}
</FormField>
