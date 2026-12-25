<script lang="ts">
	/**
	 * Login fields for a clone of a cloud-init template: user name, password
	 * and SSH keys. Renders nothing when the selected source cannot take a
	 * login. Shared by the simple wizard and the detailed wizard's Base step.
	 */
	import { getVmCreateContext } from './create.svelte';
	import LoginFieldInputs from './LoginFieldInputs.svelte';
	import { NO_LOGIN_ERRORS } from './cloud-init-login';
	import { m } from '#lib/paraglide/messages.js';
	import FormSection from '#lib/shared/ui/FormSection.svelte';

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
			<LoginFieldInputs bind:user={form.loginUser} bind:password={form.loginPassword} bind:sshKeys={form.loginSshKeys} {errors} />
			{#if form.selectedTemplate()?.fixedAddress}
				<p class="mt-4 text-sm text-muted-foreground" data-testid="vm-create-fixed-address">{m['vms.create.fixedAddress']()}</p>
			{/if}
		</FormSection>
	</div>
{/if}
