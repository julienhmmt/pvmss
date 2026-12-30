<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { onMount } from 'svelte';
	import PoolDetailPage from '#lib/features/admin-pools/PoolDetailPage.svelte';
	import { setAdminPoolDetailContext } from '#lib/features/admin-pools/pool-detail.svelte.js';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';

	const store = setAdminPoolDetailContext();
	const toast = getToastContext();
	const poolName: string = $derived(page.params.name ?? '');
	const clusterHint: string = $derived(page.url.searchParams.get('cluster') ?? '');

	onMount(() => {
		void store.load(poolName, clusterHint);
		return onVisibleRefresh(() => void store.refreshIfStale());
	});
</script>

<PoolDetailPage
	detail={store.detail}
	loading={store.loading}
	error={store.error}
	notFound={store.notFound}
	deleting={store.deleting}
	deleteError={store.deleteError}
	onRefresh={() => void store.refresh()}
	savingComment={store.savingComment}
	commentError={store.commentError}
	override={store.override}
	overrideSaving={store.overrideSaving}
	overrideError={store.overrideError}
	onSaveOverride={(maxVms,cpu,ram) => store.saveOverride(maxVms,cpu,ram)}
	onRemoveOverride={() => store.removeOverride()}
	onUpdateComment={(comment) => store.updateComment(comment)}
	onDelete={() => store.remove()}
	onDeleted={(userDeleted) => {
		if (userDeleted) toast.success(m['admin.pools.deleted']({ name: poolName }));
		void goto(userDeleted ? resolve('/admin/pools') : `${resolve('/admin/pools')}?userDeleteFailed=${encodeURIComponent(poolName)}`);
	}}
	togglingDisabled={store.togglingDisabled}
	disabledError={store.disabledError}
	onSetDisabled={(disabled) => store.setDisabled(disabled)}
	resetting={store.resetting}
	onResetPassword={(password) => store.resetPassword(password)}
	onResetTotp={(admin) => store.resetTotp(admin)}
/>
