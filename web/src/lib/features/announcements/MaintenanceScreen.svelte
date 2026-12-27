<script lang="ts">
	import { resolve } from '$app/paths';
	import BrandPanel from '#lib/shared/ui/BrandPanel.svelte';
	import ButtonLink from '#lib/shared/ui/ButtonLink.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import WarningIcon from '#lib/shared/ui/icons/WarningIcon.svelte';
	import { formatDateTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Maintenance } from './announcements.svelte.js';

	let { maintenance }: { maintenance: Maintenance } = $props();
</script>

<svelte:head>
	<title>{m['maintenance.title']()}</title>
</svelte:head>

<div class="grid min-h-screen w-full grid-cols-1 bg-background text-foreground lg:grid-cols-2" data-testid="maintenance-screen">
	<!-- On phones the message comes first. -->
	<div class="hidden lg:contents"><BrandPanel /></div>

	<main id="main-content" class="flex flex-col items-center justify-center p-6 sm:p-10">
		<div class="w-full max-w-md">
			<Card pad="lg" class="flex flex-col gap-6">
				<div class="flex flex-col items-center gap-4 text-center" role="status">
					<div class="rounded-full border border-warning-soft-border bg-warning-soft p-3 text-warning-soft-foreground" aria-hidden="true">
						<WarningIcon class="h-6 w-6" />
					</div>
					<h1 id="page-heading" tabindex="-1" class="text-2xl font-semibold tracking-tight outline-none">{m['maintenance.title']()}</h1>
					<p class="whitespace-pre-line text-sm wrap-anywhere">{maintenance.message}</p>
					<p class="text-sm font-medium">
						{maintenance.endsAt ? m['maintenance.expectedEnd']({ time: formatDateTime(maintenance.endsAt) }) : m['maintenance.noEnd']()}
					</p>
					<p class="text-sm text-muted-foreground">{m['maintenance.vmsKeepRunning']()}</p>
				</div>
				<ButtonLink href={resolve('/login')} variant="secondary">{m['maintenance.adminSignIn']()}</ButtonLink>
			</Card>
		</div>
	</main>
</div>
