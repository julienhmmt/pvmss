<script lang="ts">
	/**
	 * The machine's cloud-init account, and the dialog that changes it. Renders
	 * nothing on a machine that cannot take a login. A change reaches the
	 * machine the next time Proxmox starts it, not when it is saved.
	 */
	import { getVmDetailContext } from './detail.svelte';
	import { isWindowsOs } from './connection';
	import { loginErrors, loginRequest, NO_LOGIN_ERRORS } from '#lib/features/vm-create/cloud-init-login.js';
	import LoginFieldInputs from '#lib/features/vm-create/LoginFieldInputs.svelte';
	import { ApiRequestError, get, put } from '#lib/shared/api/client.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Dialog from '#lib/shared/ui/Dialog.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface MachineLogin {
		user: string;
		sshKeys: string[];
		passwordSet: boolean;
		loginEditable: boolean;
		ipAddress?: string;
	}

	const store = getVmDetailContext();
	const toast = getToastContext();
	const path = `/api/v1/vms/${encodeURIComponent(store.cluster)}/${store.vmid}/cloudinit`;

	let login = $state.raw<MachineLogin | null>(null);
	let open = $state(false);
	let saving = $state(false);
	let submitted = $state(false);
	let saveError = $state<string | null>(null);
	let user = $state('');
	let password = $state('');
	let sshKeys = $state('');

	const errors = $derived(login ? loginErrors({ user, password, sshKeys }, login) : NO_LOGIN_ERRORS);
	const valid = $derived(Object.values(errors).every((error) => error === null));

	// An unreadable login only hides the card: the rest of the page still works.
	async function load(): Promise<void> {
		try {
			login = await get<MachineLogin>(path);
		} catch {
			login = null;
		}
	}

	let requested = false;
	$effect(() => {
		if (requested || !store.entity || isWindowsOs(store.entity.ostype)) return;
		requested = true;
		void load();
	});

	function edit(): void {
		user = login?.user ?? '';
		password = '';
		sshKeys = login?.sshKeys.join('\n') ?? '';
		submitted = false;
		saveError = null;
		open = true;
	}

	function close(): void {
		open = false;
		password = '';
	}

	async function save(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		submitted = true;
		if (!valid || saving) return;
		saving = true;
		saveError = null;
		try {
			await put(path, loginRequest({ user, password, sshKeys }));
			close();
			toast.success(m['vms.detail.login.saved']());
			await load();
		} catch (err) {
			saveError = err instanceof ApiRequestError ? err.message : m['vms.detail.login.errorSave']();
		} finally {
			saving = false;
		}
	}
</script>

{#if login?.loginEditable}
	<Card pad="lg" aria-labelledby="vm-login-title" data-testid="vm-login">
		<div class="flex flex-wrap items-center justify-between gap-4">
			<div class="min-w-0">
				<h2 id="vm-login-title" class="text-lg font-semibold">{m['vms.detail.login.title']()}</h2>
				<p class="mt-1 text-sm text-muted-foreground" data-testid="vm-login-summary">
					{login.user === ''
						? m['vms.detail.login.summaryNone']()
						: m['vms.detail.login.summary']({ user: login.user, count: login.sshKeys.length })}
				</p>
				{#if login.ipAddress}
					<p class="mt-1 text-sm text-muted-foreground" data-testid="vm-fixed-address">{m['vms.detail.login.address']({ address: login.ipAddress })}</p>
				{/if}
			</div>
			<Button variant="secondary" onclick={edit} data-testid="vm-login-edit">{m['vms.detail.login.edit']()}</Button>
		</div>
	</Card>

	<Dialog bind:open labelledBy="vm-login-dialog-title" onClose={close} size="lg">
		<h2 id="vm-login-dialog-title" class="mb-4 text-lg font-semibold">{m['vms.detail.login.edit']()}</h2>
		<form class="grid gap-4" onsubmit={save} novalidate>
			<Alert tone="warning" role="status">
				<ul class="grid list-disc gap-1 pl-4">
					<li>{m['vms.detail.login.warnRestart']()}</li>
					<li>{m['vms.detail.login.warnFingerprint']()}</li>
					<li>{m['vms.detail.login.warnKeeps']()}</li>
				</ul>
			</Alert>
			<LoginFieldInputs
				bind:user
				bind:password
				bind:sshKeys
				errors={submitted ? errors : NO_LOGIN_ERRORS}
				passwordHint={login.passwordSet ? m['vms.detail.login.passwordHint']() : m['vms.create.login.passwordHint']()}
			/>
			{#if saveError}<Alert data-testid="vm-login-error">{saveError}</Alert>{/if}
			<div class="flex justify-end gap-2">
				<Button type="button" variant="ghost" onclick={close}>{m['common.cancel']()}</Button>
				<Button type="submit" loading={saving} data-testid="vm-login-save">{m['common.save']()}</Button>
			</div>
		</form>
	</Dialog>
{/if}
