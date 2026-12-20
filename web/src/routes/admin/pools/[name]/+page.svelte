<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { onMount } from 'svelte';
	import PoolDetailPage from '#lib/features/admin-pools/PoolDetailPage.svelte';
	import { setAdminPoolDetailContext } from '#lib/features/admin-pools/pool-detail.svelte.js';
	import { onVisibleRefresh } from '#lib/shared/visibility-refresh.js';

	const store = setAdminPoolDetailContext();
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
	onSaveOverride={(maxVms) => store.saveOverride(maxVms)}
	onRemoveOverride={() => store.removeOverride()}
	onUpdateComment={(comment) => store.updateComment(comment)}
	onDelete={() => store.remove()}
	onDeleted={(userDeleted) =>
		void goto(userDeleted ? resolve('/admin/pools') : `${resolve('/admin/pools')}?userDeleteFailed=${encodeURIComponent(poolName)}`)}
	togglingDisabled={store.togglingDisabled}
	disabledError={store.disabledError}
	onSetDisabled={(disabled) => store.setDisabled(disabled)}
	resetting={store.resetting}
	onResetPassword={(password) => store.resetPassword(password)}
	onResetTotp={(admin) => store.resetTotp(admin)}
/>
