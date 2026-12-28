<script lang="ts">
	/**
	 * Admin-authored banners, and the maintenance notice: administrators always
	 * see that the mode is on, and the sign-in pages say who can still sign in.
	 */
	import { resolve } from '$app/paths';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import CloseIcon from '#lib/shared/ui/icons/CloseIcon.svelte';
	import ErrorIcon from '#lib/shared/ui/icons/ErrorIcon.svelte';
	import InfoIcon from '#lib/shared/ui/icons/InfoIcon.svelte';
	import WarningIcon from '#lib/shared/ui/icons/WarningIcon.svelte';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';
	import { getAnnouncementsContext, type AnnouncementSeverity } from './announcements.svelte.js';

	const announcements = getAnnouncementsContext();
	const session = getSessionContext();

	const STYLES: Record<AnnouncementSeverity, { wrap: string; icon: typeof InfoIcon; label: () => string }> = {
		info: { wrap: 'border-info-soft-border bg-info-soft text-info-soft-foreground', icon: InfoIcon, label: m['announcement.severity.info'] },
		warning: { wrap: 'border-warning-soft-border bg-warning-soft text-warning-soft-foreground', icon: WarningIcon, label: m['announcement.severity.warning'] },
		critical: { wrap: 'border-destructive-soft-border bg-destructive-soft text-destructive-soft-foreground', icon: ErrorIcon, label: m['announcement.severity.critical'] }
	};

	const maintenance = $derived(announcements.maintenance);
	const maintenanceText = $derived.by(() => {
		if (!session.isAdmin) return m['login.error.maintenance']();
		return maintenance?.overridden ? m['maintenance.adminOverridden']() : m['maintenance.adminBanner']();
	});
</script>

{#if maintenance}
	<!-- Sticky under the 3.5rem header: administrators must not lose sight of it. -->
	<div
		role="status"
		class="border-b px-4 py-2 text-center text-sm {STYLES.warning.wrap} {session.isAdmin ? 'sticky top-14 z-20' : ''}"
		data-testid="maintenance-banner"
	>
		<WarningIcon class="mr-1.5 inline h-4 w-4 align-text-bottom" />
		<span class="font-medium">{maintenanceText}</span>
		{#if maintenance.endsAt}
			<span>{m['maintenance.expectedEnd']({ time: formatDateTime(maintenance.endsAt) })}</span>
		{/if}
		{#if session.isAdmin && !session.restricted}
			<a href={resolve('/admin/announcements')} class="pv-focus ml-2 rounded-sm underline underline-offset-2 hover:no-underline">{m['maintenance.manage']()}</a>
		{/if}
	</div>
{/if}

{#if announcements.visible.length > 0}
	<section aria-label={m['announcement.region']()} aria-live="polite">
		{#each announcements.visible as item (item.id)}
			{const style = $derived(STYLES[item.severity])}
			{const Icon = $derived(style.icon)}
			<div class="flex items-start gap-2.5 border-b px-4 py-2 text-sm {style.wrap}" data-testid="announcement">
				<Icon class="mt-0.5 h-4 w-4 shrink-0" />
				<p class="min-w-0 flex-1 whitespace-pre-line wrap-anywhere"><span class="sr-only">{style.label()}: </span>{item.message}</p>
				{#if item.dismissible}
					<button
						type="button"
						class="pv-focus shrink-0 rounded-sm p-0.5 hover:opacity-70"
						aria-label={m['announcement.dismiss']()}
						onclick={() => announcements.dismiss(item)}
					>
						<CloseIcon class="h-4 w-4" />
					</button>
				{/if}
			</div>
		{/each}
	</section>
{/if}
