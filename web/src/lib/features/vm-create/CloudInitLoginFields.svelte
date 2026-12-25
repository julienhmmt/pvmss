<script lang="ts">
	/**
	 * Login fields for a clone of a cloud-init template: user name, password
	 * and SSH keys. Renders nothing when the selected source cannot take a
	 * login. Shared by the simple wizard and the detailed wizard's Base step.
	 */
	import { getVmCreateContext } from './create.svelte';
	import { NO_LOGIN_ERRORS } from './cloud-init-login';
	import { m } from '#lib/paraglide/messages.js';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import FormSection from '#lib/shared/ui/FormSection.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import Textarea from '#lib/shared/ui/Textarea.svelte';

	interface Props {
		showErrors?: boolean;
		step?: number;
	}

	let { showErrors = false, step }: Props = $props();

	const form = getVmCreateContext();

	let left = $state(false);
	const errors = $derived(showErrors || left ? form.loginErrors() : NO_LOGIN_ERRORS);

	// Judge the three fields together, once the user has left the group.
	function onfocusout(event: FocusEvent): void {
		const group = event.currentTarget as HTMLElement;
		if (!(event.relatedTarget instanceof Node && group.contains(event.relatedTarget))) left = true;
	}
</script>

{#if form.canSetLogin()}
	<div {onfocusout} data-testid="vm-create-login">
		<FormSection {...step !== undefined && { step }} legend={m['vms.create.login.title']()} description={m['vms.create.login.help']()}>
			<FormField label={m['vms.create.login.user']()} hint={m['vms.create.login.userHint']()} error={errors.user}>
				{#snippet children({ id, describedBy, invalid })}
					<TextField {id} {describedBy} {invalid} bind:value={form.loginUser} maxLength={32} autocomplete="off" autocapitalize="none" spellcheck={false} />
				{/snippet}
			</FormField>
			<FormField label={m['vms.create.login.password']()} hint={m['vms.create.login.passwordHint']()} error={errors.password}>
				{#snippet children({ id, describedBy, invalid })}
					<TextField {id} {describedBy} {invalid} type="password" reveal bind:value={form.loginPassword} maxLength={128} autocomplete="new-password" />
				{/snippet}
			</FormField>
			<FormField label={m['vms.create.login.sshKeys']()} optional hint={m['vms.create.login.sshKeysHint']()} error={errors.sshKeys}>
				{#snippet children({ id, describedBy, invalid })}
					<Textarea {id} {describedBy} {invalid} mono rows={3} bind:value={form.loginSshKeys} placeholder="ssh-ed25519 AAAA..." autocomplete="off" spellcheck={false} />
				{/snippet}
			</FormField>
		</FormSection>
	</div>
{/if}
