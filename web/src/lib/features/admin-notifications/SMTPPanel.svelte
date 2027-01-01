<script lang="ts">
	import { onMount } from 'svelte';
	import { get, put, post } from '#lib/shared/api/client.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import Pill from '#lib/shared/ui/Pill.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import TextField from '#lib/shared/ui/TextField.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Settings {
		enabled: boolean;
		host: string;
		port: number;
		from: string;
		admin: string;
		username: string;
		hasPassword: boolean;
		allowPrivate: boolean;
	}
	const path = '/api/v1/admin/notifications/smtp';
	let settings = $state<Settings>();
	let original = $state('');
	let password = $state('');
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);
	let editing = $state(false);
	const dirty = $derived(password !== '' || JSON.stringify(settings) !== original);
	// What the server has stored, not the unsaved edits of the form.
	const saved = $derived(original ? (JSON.parse(original) as Settings) : undefined);
	const status = $derived(
		!saved?.host
			? { tone: 'warn' as const, label: m['admin.notifications.notConfigured']() }
			: saved.enabled
				? { tone: 'ok' as const, label: m['admin.webhook.current.on']() }
				: { tone: 'info' as const, label: m['admin.webhook.current.off']() }
	);
	function reset(data: Settings) {
		settings = data;
		original = JSON.stringify(data);
		password = '';
	}
	onMount(() => {
		void get<Settings>(path)
			.then(reset)
			.catch(() => {
				error = m['admin.smtp.load']();
			});
	});
	function close() {
		if (saved) reset({ ...saved });
		editing = false;
		error = '';
	}
	async function submit(test: boolean) {
		busy = true;
		notice = '';
		error = '';
		try {
			if (test) {
				const result = await post<{ delivered: boolean }>(path + '/test');
				if (result.delivered) notice = m['admin.webhook.testSent']();
				else error = m['admin.webhook.testError']();
			} else {
				reset(await put<Settings>(path, { ...settings, password }));
				notice = m['admin.smtp.saved']();
				editing = false;
			}
		} catch {
			error = test ? m['admin.webhook.testError']() : m['admin.smtp.invalid']();
		} finally {
			busy = false;
		}
	}
</script>

<Card pad="lg" title={m['admin.smtp.title']()} description={m['admin.smtp.description']()}>
	{#snippet actions()}
		{#if saved}<Pill tone={status.tone} label={status.label} />{/if}
	{/snippet}
	<div class="grid gap-4">
		{#if settings && saved && !editing}
			{#if saved.host}
				<dl class="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]" data-testid="smtp-summary">
					<dt class="text-muted-foreground">{m['admin.smtp.host']()}</dt>
					<dd class="break-all font-mono">{saved.host}:{saved.port}</dd>
					<dt class="text-muted-foreground">{m['admin.smtp.from']()}</dt>
					<dd class="break-all">{saved.from}</dd>
					<dt class="text-muted-foreground">{m['admin.smtp.admin']()}</dt>
					<dd class="break-all">{saved.admin}</dd>
					<dt class="text-muted-foreground">{m['admin.smtp.username']()}</dt>
					<dd class="break-all">{saved.username || m['admin.webhook.current.secretNone']()}</dd>
					<dt class="text-muted-foreground">{m['admin.smtp.password']()}</dt>
					<dd>{saved.hasPassword ? m['admin.webhook.current.secretSet']() : m['admin.webhook.current.secretNone']()}</dd>
					<dt class="text-muted-foreground">{m['admin.webhook.current.private']()}</dt>
					<dd>
						{saved.allowPrivate ? m['admin.webhook.current.privateAllowed']() : m['admin.webhook.current.privateRefused']()}
					</dd>
				</dl>
			{:else}
				<p class="text-sm text-muted-foreground">{m['admin.smtp.none']()}</p>
			{/if}
			<div class="flex flex-wrap items-center gap-2">
				<Button
					variant={saved.host ? 'secondary' : 'primary'}
					onclick={() => {
						editing = true;
						notice = '';
						error = '';
					}}>{saved.host ? m['common.edit']() : m['admin.smtp.configure']()}</Button
				>
				{#if saved.host}
					<Button variant="secondary" disabled={busy} onclick={() => submit(true)}>{m['admin.webhook.test']()}</Button>
				{/if}
			</div>
		{:else if settings}
		<form
				class="grid gap-4"
				onsubmit={(e) => {
					e.preventDefault();
					void submit(false);
				}}
			>
				<Checkbox
					label={m['admin.webhook.enabled']()}
					hint={m['admin.webhook.enabledHint']()}
					bind:checked={settings.enabled}
				/>
				<fieldset class="grid gap-4 sm:grid-cols-2" disabled={busy}>
					<FormField label={m['admin.smtp.host']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="text" required bind:value={settings!.host} />
						{/snippet}
					</FormField>
					<FormField label={m['admin.smtp.port']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="number" min={1} max={65535} required bind:value={settings!.port} />
						{/snippet}
					</FormField>
					<FormField label={m['admin.smtp.from']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="email" required bind:value={settings!.from} />
						{/snippet}
					</FormField>
					<FormField label={m['admin.smtp.admin']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="email" required bind:value={settings!.admin} />
						{/snippet}
					</FormField>
					<FormField label={m['admin.smtp.username']()} optional hint={m['admin.smtp.auth']()}>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="text" autocomplete="off" bind:value={settings!.username} />
						{/snippet}
					</FormField>
					<FormField
						label={m['admin.smtp.password']()}
						optional
						hint={settings.hasPassword ? m['admin.smtp.stored']() : undefined}
					>
						{#snippet children({ id, describedBy })}
							<TextField {id} {describedBy} type="password" autocomplete="new-password" reveal bind:value={password} />
						{/snippet}
					</FormField>
				</fieldset>
				<Checkbox label={m['admin.webhook.allowPrivate']()} bind:checked={settings.allowPrivate} />
		<div class="flex flex-wrap items-center gap-2">
					<Button type="submit" disabled={!dirty || busy}>{m['common.save']()}</Button>
					<Button type="button" variant="secondary" disabled={busy} onclick={close}>{m['common.cancel']()}</Button>
				</div>
			</form>
		{/if}
		{#if error}<Alert>{error}</Alert>{/if}
		{#if notice}<p role="status" class="text-sm text-muted-foreground">{notice}</p>{/if}
	</div>
</Card>
