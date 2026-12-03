<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { m } from '#lib/paraglide/messages.js';
	import BrandPanel from '#lib/shared/ui/BrandPanel.svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import ErrorIcon from '#lib/shared/ui/icons/ErrorIcon.svelte';
</script>

<svelte:head>
	<title>{m['accountDisabled.pageTitle']()}</title>
</svelte:head>

<!-- Same layout as the login and error screens; reached after a sign-in by a user an admin turned off. -->
<div class="grid w-full flex-1 grid-cols-1 lg:grid-cols-2">
	<BrandPanel mode="error" />

	<div class="flex flex-col items-center justify-center p-6 sm:p-10">
		<div class="w-full max-w-sm">
			<section role="alert" aria-live="assertive" aria-label={m['accountDisabled.title']()}>
				<Card pad="lg" class="flex flex-col gap-6">
					<div class="flex flex-col items-center gap-4 text-center">
						<div class="rounded-full bg-destructive p-3 text-destructive-foreground" aria-hidden="true">
							<ErrorIcon class="h-6 w-6" />
						</div>
						<div>
							<h1 class="text-2xl font-semibold tracking-tight">{m['accountDisabled.title']()}</h1>
							<p class="mt-2 text-sm text-muted-foreground">{m['accountDisabled.description']()}</p>
						</div>
					</div>
					<Button focusOnMount onclick={() => void goto(resolve('/login'))}>
						{m['accountDisabled.backToLogin']()}
					</Button>
				</Card>
			</section>
		</div>
	</div>
</div>
