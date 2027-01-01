<script lang="ts">
	// Account preferences reuse the shell theme and locale stores, so changes
	// here persist exactly like the sidebar controls (DESIGN.md §6.7).
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { getThemeContext, PALETTES } from '#lib/features/chrome/theme.svelte.js';
	import ThemeToggle from '#lib/features/chrome/ThemeToggle.svelte';
	import { getLocaleContext, LOCALE_NAMES, SUPPORTED_LOCALES } from '#lib/features/chrome/locale.svelte.js';
	import type { Locale } from '#lib/paraglide/runtime.js';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import Select from '#lib/shared/ui/Select.svelte';
	import ProfileEmailSection from '#lib/features/auth/ProfileEmailSection.svelte';
	import ProfilePasswordSection from '#lib/features/auth/ProfilePasswordSection.svelte';
	import ProfileTotpSection from '#lib/features/auth/ProfileTotpSection.svelte';
	import { accountInitials } from '#lib/shared/initials.js';
	import { m } from '#lib/paraglide/messages.js';

	const theme = getThemeContext();
	const session = getSessionContext();
	const locale = getLocaleContext();

	const name = $derived(session.principal?.displayName || session.principal?.username || '');
	const initials = $derived(accountInitials(name));
	const sourceLabel = $derived(
		session.principal?.provider === 'local'
			? m['account.source.local']()
			: session.principal?.provider === 'bootstrap'
				? m['account.source.bootstrap']()
				: session.principal?.provider === 'oidc'
					? m['account.source.oidc']()
					: m['account.source.pve']()
	);

	const languageOptions = SUPPORTED_LOCALES.map((value) => ({ value, label: LOCALE_NAMES[value] }));
</script>

<svelte:head>
	<title>{m['account.title']()}</title>
</svelte:head>

<section class="w-full">
	<PageHeader
		eyebrow={m['account.eyebrow']()}
		title={m['account.heading']()}
		focusTarget
		divider={false}
	/>

	<Card as="div" pad="none" data-testid="account-panel">
		<div class="flex items-center gap-4 p-6">
			<span class="flex h-14 w-14 shrink-0 items-center justify-center rounded-full bg-sidebar-accent text-lg font-semibold text-sidebar-accent-foreground" aria-hidden="true">
				{initials}
			</span>
			<div class="min-w-0">
				<p class="truncate text-lg font-semibold" data-testid="account-name">{name}</p>
				<p class="text-sm text-muted-foreground">
					{m['account.personal']()}
					{#if session.principal?.clusterDisplayName || session.principal?.cluster}
						· {m['account.signedInOn']({ cluster: session.principal.clusterDisplayName || session.principal.cluster })}
					{/if}
				</p>
				<p class="mt-1 text-xs text-muted-foreground" data-testid="account-source">
					{m['account.sourceLabel']({ source: sourceLabel })}
				</p>
			</div>
		</div>

		<div class="flex flex-wrap items-center justify-between gap-4 border-t border-border px-6 py-5">
			<div class="min-w-0">
				<p class="font-medium">{m['account.appearanceTitle']()}</p>
				<p class="text-sm text-muted-foreground">{m['account.appearanceBody']()}</p>
			</div>
			<div data-testid="account-theme">
				<ThemeToggle />
			</div>
		</div>

		<fieldset class="min-w-0 border-t border-border px-6 py-5">
			<legend class="sr-only">{m['account.paletteTitle']()}</legend>
			<p class="font-medium" aria-hidden="true">{m['account.paletteTitle']()}</p>
			<p class="text-sm text-muted-foreground">{m['account.paletteBody']()}</p>
			<div class="mt-3 grid grid-cols-1 gap-2 sm:grid-cols-3">
				{#each PALETTES as palette (palette)}
					<label class="flex cursor-pointer items-center gap-3 rounded-lg border border-border p-3 hover:bg-muted has-checked:border-primary has-checked:bg-primary/5 has-focus-visible:ring-2 has-focus-visible:ring-ring">
						<span aria-hidden="true" data-palette={palette} class="dark flex h-9 w-14 shrink-0 gap-1 overflow-hidden rounded-md border border-border bg-background p-1">
							<span class="w-2 rounded-sm bg-sidebar"></span>
							<span class="flex flex-1 flex-col justify-center gap-1 rounded-sm bg-card px-1">
								<span class="h-1 w-3/4 rounded bg-primary"></span>
								<span class="h-0.5 rounded bg-muted-foreground"></span>
							</span>
						</span>
						<span class="text-sm font-medium capitalize">{palette}</span>
						<input type="radio" name="palette" value={palette} checked={theme.palette === palette}
							onchange={() => theme.setPalette(palette)} class="ml-auto size-4 accent-primary" />
					</label>
				{/each}
			</div>
		</fieldset>

		<div class="flex flex-wrap items-center justify-between gap-4 border-t border-border px-6 py-5">
			<div class="min-w-0">
				<p class="font-medium">{m['account.languageTitle']()}}</p>
				<p class="text-sm text-muted-foreground">{m['account.languageBody']()}</p>
			</div>
			<label class="flex items-center gap-2">
				<span class="sr-only">{m['account.languageLabel']()}</span>
				<Select
					class="w-auto min-w-[9rem]"
					value={locale.current}
					options={languageOptions}
					onchange={(event: Event) => locale.set((event.currentTarget as HTMLSelectElement).value as Locale)}
					data-testid="account-language"
				/>
			</label>
		</div>
	</Card>

	{#if session.principal?.pool && session.principal.cluster}
		{#key JSON.stringify([session.principal.cluster, session.principal.pool, session.principal.username])}
			<ProfileEmailSection />
		{/key}
	{/if}

	{#if session.principal?.provider === 'oidc'}
		<p class="text-sm text-muted-foreground" data-testid="profile-sso-note">{m['profile.password.ssoNote']()}</p>
	{:else}
		<ProfilePasswordSection />
		<ProfileTotpSection />
	{/if}
</section>
