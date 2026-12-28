<script lang="ts">
	import { untrack } from 'svelte';
	import type { AnnouncementSeverity } from '#lib/features/announcements/announcements.svelte.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Checkbox from '#lib/shared/ui/Checkbox.svelte';
	import DateTimeField from '#lib/shared/ui/DateTimeField.svelte';
	import FormField from '#lib/shared/ui/FormField.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import { nextHour } from '#lib/shared/calendar.js';
	import { dateTimeInputPattern, formatDateTimeInput, parseDateTimeInput } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { AnnouncementInput } from './admin-announcements.svelte.js';

	interface Props {
		/** The announcement to edit; null creates one. */
		initial: AnnouncementInput | null;
		saving: boolean;
		error: string | null;
		onSave: (input: AnnouncementInput) => void;
		onCancel: () => void;
	}

	let { initial, saving, error, onSave, onCancel }: Props = $props();

	const MAX_LENGTH = 500;
	const start = untrack(() => initial);
	const dateText = (iso: string | null | undefined): string => (iso ? formatDateTimeInput(new Date(iso)) : '');

	let message = $state(start?.message ?? '');
	let severity = $state<AnnouncementSeverity>(start?.severity ?? 'info');
	let startText = $state(dateText(start?.startsAt));
	let endText = $state(dateText(start?.endsAt));
	let enabled = $state(start?.enabled ?? true);
	let showOnLogin = $state(start?.showOnLogin ?? false);
	let dismissible = $state(start?.dismissible ?? false);
	let blocksAccess = $state(start?.blocksAccess ?? false);
	let submitted = $state(false);

	const pattern = dateTimeInputPattern();
	const severities = [
		{ value: 'info', label: m['announcement.severity.info']() },
		{ value: 'warning', label: m['announcement.severity.warning']() },
		{ value: 'critical', label: m['announcement.severity.critical']() }
	];

	const startsAt = $derived(parseDateTimeInput(startText));
	const endsAt = $derived(parseDateTimeInput(endText));
	const endFallback = $derived(startsAt ? nextHour(startsAt) : null);
	const messageError = $derived(message.trim() === '' ? m['admin.announcements.messageRequired']() : null);
	const startError = $derived(startText.trim() !== '' && startsAt === null ? m['admin.announcements.dateInvalid']({ pattern }) : null);
	const endError = $derived.by(() => {
		if (endText.trim() === '') return null;
		if (endsAt === null) return m['admin.announcements.dateInvalid']({ pattern });
		return startsAt !== null && endsAt <= startsAt ? m['admin.announcements.endBeforeStart']() : null;
	});

	function submit(): void {
		submitted = true;
		if (messageError !== null || startError !== null || endError !== null) return;
		onSave({
			message: message.trim(),
			severity,
			startsAt: startsAt?.toISOString() ?? null,
			endsAt: endsAt?.toISOString() ?? null,
			enabled,
			showOnLogin,
			dismissible,
			blocksAccess
		});
	}
</script>

<form
	class="space-y-4"
	novalidate
	onsubmit={(event) => {
		event.preventDefault();
		submit();
	}}
>
	{#if error}<Alert>{error}</Alert>{/if}
	<FormField label={m['admin.announcements.message']()} hint={m['admin.announcements.messageHint']()} required error={submitted ? messageError : null}>
		{#snippet children({ id, describedBy, invalid })}
			<textarea
				{id}
				class="pv-input"
				rows="4"
				maxlength={MAX_LENGTH}
				aria-describedby={describedBy}
				aria-invalid={invalid ? 'true' : undefined}
				required
				bind:value={message}
			></textarea>
		{/snippet}
	</FormField>
	<Checkbox
		variant="warning"
		label={m['admin.announcements.blocksAccess']()}
		hint={m['admin.announcements.blocksAccessHint']()}
		bind:checked={blocksAccess}
		data-testid="announcement-blocks"
	/>
	<div class="grid gap-4 sm:grid-cols-2">
		<FormField label={m['admin.announcements.startsAt']()} hint={m['admin.announcements.startHint']({ pattern })} error={submitted ? startError : null}>
			{#snippet children({ id, describedBy, invalid })}
				<DateTimeField {id} {describedBy} {invalid} label={m['admin.announcements.startsAt']()} bind:value={startText} />
			{/snippet}
		</FormField>
		<FormField label={m['admin.announcements.endsAt']()} hint={m['admin.announcements.endHint']({ pattern })} error={submitted ? endError : null}>
			{#snippet children({ id, describedBy, invalid })}
				<DateTimeField {id} {describedBy} {invalid} label={m['admin.announcements.endsAt']()} fallback={endFallback} bind:value={endText} />
			{/snippet}
		</FormField>
	</div>
	<Checkbox label={m['admin.announcements.enabled']()} hint={m['admin.announcements.enabledHint']()} bind:checked={enabled} />
	{#if !blocksAccess}
		<!-- A maintenance has its own screen: always public, never dismissed. -->
		<FormField label={m['admin.announcements.severity']()}>
			{#snippet children({ id, describedBy })}
				<Select {id} {describedBy} options={severities} value={severity} onchange={(e: Event) => (severity = (e.currentTarget as HTMLSelectElement).value as AnnouncementSeverity)} />
			{/snippet}
		</FormField>
		<Checkbox label={m['admin.announcements.showOnLogin']()} hint={m['admin.announcements.showOnLoginHint']()} bind:checked={showOnLogin} />
		<Checkbox label={m['admin.announcements.dismissible']()} bind:checked={dismissible} />
	{/if}
	<div class="flex justify-end gap-2 pt-2">
		<Button variant="secondary" onclick={onCancel}>{m['common.cancel']()}</Button>
		<Button type="submit" loading={saving}>{m['common.save']()}</Button>
	</div>
</form>
