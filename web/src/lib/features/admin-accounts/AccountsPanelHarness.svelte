<script lang="ts">
	// Test-only: provides the contexts AccountsPanel reads and hands the store back.
	import AccountsPanel from './AccountsPanel.svelte';
	import { setAdminAccountsContext, type AdminAccountsStore } from './accounts.svelte.js';
	import { setToastContext } from '#lib/shared/ui/toast.svelte.js';

	let { onStore }: { onStore: (store: AdminAccountsStore) => void } = $props();
	setToastContext();
	// svelte-ignore state_referenced_locally
	onStore(setAdminAccountsContext());
</script>

<AccountsPanel />
