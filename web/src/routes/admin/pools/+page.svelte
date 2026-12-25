<script lang="ts">
	import { navigating, page } from '$app/state';
	import { onMount } from 'svelte';
	import { currentUrl, writeUrl } from '#lib/shared/shallow-url.js';
	import PoolsPage from '#lib/features/admin-pools/PoolsPage.svelte';
	import { setAdminPoolsContext } from '#lib/features/admin-pools/pools.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';

	const store = setAdminPoolsContext();
	const toast = getToastContext();
	const startCreating = currentUrl().searchParams.has('create');

	/** Drops ?create once any running navigation is done: writing the URL earlier would abort it. */
	async function dropCreateParam(): Promise<void> {
		try {
			await navigating.complete;
		} catch {
			return; // The user already went somewhere else.
		}
		const url = new URL(currentUrl().href);
		url.search = '';
		writeUrl(url, { replace: true });
	}

	onMount(() => {
		// Set by the detail page when the pool was deleted but its Proxmox account was not.
		const failed = page.url.searchParams.get('userDeleteFailed');
		if (failed) store.warnUserDeleteFailed(failed);
		// One-shot: Back from a pool page must not reopen the dialog.
		if (startCreating) void dropCreateParam();
		void store.load();
		return onVisibleRefresh(() => void store.refreshIfStale());
	});
</script>

<PoolsPage
	pools={store.pools}
	loading={store.loading}
	error={store.error}
	saving={store.saving}
	saveError={store.saveError}
	deleting={store.deleting}
	deleteError={store.deleteError}
	announce={store.announce}
	userDeleteWarning={store.userDeleteWarning}
	onDismissUserDeleteWarning={() => store.dismissUserDeleteWarning()}
	credentials={store.createdCredentials}
	clusterOptions={store.clusterOptions}
	cluster={store.cluster}
	onClusterChange={(v) => store.setCluster(v)}
	onSearch={(value) => store.applySearch(value)}
	onCreate={(name, comment, link) => store.create(name, comment, link)}
	onDelete={async (name) => {
		await store.remove(name);
		if (!store.userDeleteWarning) toast.success(m['admin.pools.deleted']({ name }));
	}}
	onDismissCredentials={() => store.dismissCredentials()}
	{startCreating}
/>
