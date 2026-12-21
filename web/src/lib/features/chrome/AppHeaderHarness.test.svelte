<script lang="ts">
	import { onMount } from 'svelte';
	import { setSessionContext } from '#lib/features/auth/session.svelte.js';
	import { setTaskTrayContext } from '#lib/features/tasks/tasks.svelte.js';
	import { setToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { setChromeContext } from './chrome.svelte';
	import { setStatusContext } from './status.svelte';
	import { setLocaleContext } from './locale.svelte';
	import { setThemeContext } from './theme.svelte';
	import AppHeader from './AppHeader.svelte';

	let { ready }: { ready: (session: ReturnType<typeof setSessionContext>, chrome: ReturnType<typeof setChromeContext>) => void } = $props();

	setTaskTrayContext();
	setToastContext();
	setLocaleContext();
	setThemeContext();
	const session = setSessionContext();
	const chrome = setChromeContext();
	setStatusContext();
	onMount(() => ready(session, chrome));
</script>

<AppHeader />
