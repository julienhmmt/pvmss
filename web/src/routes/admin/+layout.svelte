<script lang="ts">
	// The server-side RequireAdmin middleware is the real gate; this layout is UX only.
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { loginHref } from '#lib/features/auth/public-routes.js';
	import { m } from '#lib/paraglide/messages.js';

	let { children }: { children: Snippet } = $props();

	const session = getSessionContext();
	const isAdminLogin = $derived(page.route.id === '/admin/login');

	let checked = $state(false);
	let guarding = $state(false);

	async function guard(): Promise<void> {
		if (session.principal === null) {
			await session.load();
		}
		checked = true;
		// Anonymous: sign in and come back. Signed in without admin rights:
		// signing in again would not help, so go home.
		if (session.principal === null) {
			await goto(loginHref(page.url.pathname + page.url.search));
		} else if (!session.isAdmin) {
			await goto(resolve('/'));
		}
	}

	// An $effect, not onMount: /admin/login mounts this layout unchecked, and the
	// post-sign-in navigation to /admin reuses the same instance.
	$effect(() => {
		if (isAdminLogin || checked || guarding) return;
		guarding = true;
		void guard().finally(() => (guarding = false));
	});
</script>

{#if isAdminLogin}
	{@render children()}
{:else if checked && session.isAdmin}
	<div class="w-full py-2">
		{@render children()}
	</div>
{:else if !checked}
	<p class="py-8 text-center text-muted-foreground" role="status" aria-live="polite">
		{m['admin.layout.loading']()}
	</p>
{/if}
