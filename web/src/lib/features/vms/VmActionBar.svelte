<script lang="ts">
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import { getVmDetailContext, type VmAction } from './detail.svelte';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { getChromeContext } from '#lib/features/chrome/chrome.svelte.js';
	import { announceEjectedIso } from '#lib/features/notifications/notifications.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import PlayIcon from '#lib/shared/ui/icons/PlayIcon.svelte';
	import PowerOffIcon from '#lib/shared/ui/icons/PowerOffIcon.svelte';
	import StopIcon from '#lib/shared/ui/icons/StopIcon.svelte';
	import RestartIcon from '#lib/shared/ui/icons/RestartIcon.svelte';
	import ResetIcon from '#lib/shared/ui/icons/ResetIcon.svelte';
	import PauseIcon from '#lib/shared/ui/icons/PauseIcon.svelte';
	import TrashIcon from '#lib/shared/ui/icons/TrashIcon.svelte';
	import CloneIcon from '#lib/shared/ui/icons/CloneIcon.svelte';
	import CpuIcon from '#lib/shared/ui/icons/CpuIcon.svelte';
	import type { Component } from 'svelte';
	import Button from '#lib/shared/ui/Button.svelte';
	import Menu from '#lib/shared/ui/Menu.svelte';
	import CloneVmDialog from './CloneVmDialog.svelte';

	const store = getVmDetailContext();
	const toast = getToastContext();
	const chrome = getChromeContext();

	type ActionDef = {
		kind: VmAction;
		label: () => string;
		icon: Component<{ class?: string }>;
		/** Shown when the VM is in this status - the button is disabled otherwise. */
		applicable: import('./list.svelte').VmStatus[];
		variant: 'primary' | 'neutral' | 'danger';
		/** Toast message key fired on a successful action. */
		successToast: (name: string) => string;
	};

	const ACTIONS: readonly ActionDef[] = [
		{ kind: 'start', label: () => m['vms.action.start'](), icon: PlayIcon, applicable: ['stopped'], variant: 'primary', successToast: (name) => m['toast.vmStarted']({ name }) },
		{ kind: 'shutdown', label: () => m['vms.action.shutdown'](), icon: PowerOffIcon, applicable: ['running'], variant: 'neutral', successToast: (name) => m['toast.vmShutdown']({ name }) },
		{ kind: 'stop', label: () => m['vms.action.stop'](), icon: StopIcon, applicable: ['running'], variant: 'danger', successToast: (name) => m['toast.vmStopped']({ name }) },
		{ kind: 'reboot', label: () => m['vms.action.reboot'](), icon: RestartIcon, applicable: ['running'], variant: 'neutral', successToast: (name) => m['toast.vmRebooted']({ name }) },
		{ kind: 'reset', label: () => m['vms.action.reset'](), icon: ResetIcon, applicable: ['running', 'paused'], variant: 'danger', successToast: (name) => m['toast.vmReset']({ name }) },
		{ kind: 'pause', label: () => m['vms.action.pause'](), icon: PauseIcon, applicable: ['running'], variant: 'neutral', successToast: (name) => m['toast.vmPaused']({ name }) },
		{ kind: 'resume', label: () => m['vms.action.resume'](), icon: PlayIcon, applicable: ['paused'], variant: 'primary', successToast: (name) => m['toast.vmResumed']({ name }) }
	] as const;

	/**
	 * The forceful actions cut power to a running guest, so they get a
	 * confirmation step before they fire. `shutdown` and `reboot` ask the
	 * guest to stop itself and are recoverable; `start`, `pause` and `resume`
	 * are not destructive at all.
	 */
	interface Confirmation {
		title: (name: string) => string;
		message: (name: string) => string;
		confirmLabel: () => string;
	}

	const CONFIRMATIONS: Partial<Record<VmAction, Confirmation>> = {
		shutdown: {
			title: () => m['vms.detail.banner.shutdownTitle'](),
			message: () => m['vms.detail.banner.shutdownBody'](),
			confirmLabel: () => m['vms.detail.banner.confirmShutdown']()
		},
		stop: {
			title: (name) => m['vms.confirm.forceStop.title']({ name }),
			message: () => m['vms.confirm.forceStop.message'](),
			confirmLabel: () => m['vms.confirm.forceStop.confirm']()
		},
		reset: {
			title: (name) => m['vms.confirm.reset.title']({ name }),
			message: () => m['vms.confirm.reset.message'](),
			confirmLabel: () => m['vms.confirm.reset.confirm']()
		}
	};

	interface Props {
		onDelete?: () => void;
		/** Hide both VM lifecycle actions (delete and clone). */
		hideDelete?: boolean;
		onMigrate?: (() => void) | undefined;
		/** Console header: a lead icon button plus the overflow menu. */
		compact?: boolean;
		/** Detail header only: opens the SeaBIOS retrofit confirmation (admin). */
		onRetrofit?: (() => void) | undefined;
	}

	let { onDelete = () => {}, hideDelete = false, compact = false, onMigrate, onRetrofit }: Props = $props();

	/** The forceful action awaiting confirmation, if any. */
	let pending = $state<VmAction | null>(null);
	/** Clone dialog visibility (Duplicate menu item). */
	const session = getSessionContext();
	let cloneOpen = $state(false);
	const confirmation = $derived(pending === null ? null : (CONFIRMATIONS[pending] ?? null));
	const vmName = $derived(store.entity?.name ?? '');

	function isApplicable(action: ActionDef): boolean {
		return store.entity !== null && action.applicable.includes(store.entity.status);
	}

	// Seven actions sit in this bar and at most two apply at a time. Only the
	// state-appropriate action carries a fill: `primary` (start, resume) in the
	// accent, the forceful `stop` and `reset` in the destructive red so cutting
	// power can never be mistaken for a graceful shutdown. The rest stay on the
	// neutral bordered shape. The two destructive ones also confirm first
	// (CONFIRMATIONS).
	const BUTTON_VARIANT: Record<ActionDef['variant'], 'primary' | 'secondary' | 'destructive'> = {
		primary: 'primary',
		danger: 'destructive',
		neutral: 'secondary'
	};

	async function handleAction(kind: VmAction): Promise<void> {
		const actionDef = ACTIONS.find((a) => a.kind === kind);
		const hadErrorBefore = store.actionError;
		const ejected = await store.action(kind);
		if (ejected) announceEjectedIso(ejected, vmName, toast, chrome.notifications);
		// store.action sets actionError on failure and clears it on success.
		if (store.actionError && store.actionError !== hadErrorBefore) {
			toast.error(m['toast.vmActionFailed']({ error: store.actionError }));
		} else if (actionDef && !store.actionError) {
			toast.success(actionDef.successToast(vmName));
		}
	}

	function requestAction(kind: VmAction): void {
		if (CONFIRMATIONS[kind]) {
			pending = kind;
			return;
		}
		void handleAction(kind);
	}

	async function confirmPending(): Promise<void> {
		if (pending === null) return;
		await handleAction(pending);
		pending = null;
	}
</script>

{#if compact}
	<!-- Space-constrained bar: the first applicable action keeps a visible
	     icon button, the rest (and Delete) fold into the overflow menu. -->
	{const applicableActions = $derived(ACTIONS.filter(isApplicable))}
	<!-- The visible slot belongs to the state-appropriate primary action;
	     array order only decides when none applies. -->
	{const lead = $derived(applicableActions.find((action) => action.variant === 'primary') ?? applicableActions[0])}
	{const rest = $derived(applicableActions.filter((action) => action !== lead))}
	<div class="flex flex-wrap items-center gap-2" data-testid="vm-action-bar">
		{#if lead}
			<Button
				size="sm"
				variant={BUTTON_VARIANT[lead.variant]}
				disabled={store.actionInFlight}
				onclick={() => requestAction(lead.kind)}
				data-testid="vm-action-{lead.kind}"
				title={lead.label()}
				label={lead.label()}
			>
				<lead.icon class="h-4 w-4" />
			</Button>
		{/if}
		{#if rest.length > 0 || !hideDelete}
			<Menu
				label={m['vms.action.more']()}
				testId="vm-action-menu"
				items={[
					...rest.map((action) => ({
						label: action.label(),
						icon: action.icon,
						destructive: action.variant === 'danger',
						disabled: store.actionInFlight,
						onclick: () => requestAction(action.kind),
						testId: `vm-menu-${action.kind}`
					})),
					...(hideDelete ? [] : [{
						label: m['vms.action.delete'](),
						icon: TrashIcon,
						destructive: true,
						disabled: store.deleteInFlight,
						onclick: onDelete,
						testId: 'vm-menu-delete'
					}])
				]}
			/>
		{/if}
	</div>
{:else}
	<!-- Detail header: the page renders the state-appropriate primary power
	     button itself (start / shutdown); every other applicable action folds
	     into this single overflow menu with Duplicate and Delete. -->
	{const menuActions = $derived(ACTIONS.filter((action) => isApplicable(action) && action.kind !== 'start' && action.kind !== 'shutdown'))}
	<Menu
		size="md"
		label={m['vms.action.more']()}
		testId="vm-action-menu"
		items={[
			...menuActions.map((action) => ({
				label: action.label(),
				icon: action.icon,
				destructive: action.variant === 'danger',
				disabled: store.actionInFlight,
				onclick: () => requestAction(action.kind),
				testId: `vm-menu-${action.kind}`
			})),
			...(!session?.creationBlocked && !hideDelete && store.entity !== null ? [{
				label: m['vms.clone.button'](),
				icon: CloneIcon,
				disabled: store.actionInFlight,
				onclick: () => { cloneOpen = true; },
				testId: 'vm-menu-clone'
			}] : []),
			...(onMigrate === undefined ? [] : [{
				label: m['admin.nodeDetails.migrateAction'](),
				disabled: store.actionInFlight,
				onclick: onMigrate,
				testId: 'vm-menu-migrate'
			}]),
			...(onRetrofit === undefined ? [] : [{
				label: m['vms.detail.retrofitSeabios'](),
				icon: CpuIcon,
				disabled: store.retrofitInFlight,
				onclick: onRetrofit,
				testId: 'vm-menu-retrofit'
			}]),
			...(hideDelete ? [] : [{
				label: m['vms.action.delete'](),
				icon: TrashIcon,
				destructive: true,
				disabled: store.deleteInFlight,
				onclick: onDelete,
				testId: 'vm-menu-delete'
			}])
		]}
	/>
{/if}

{#if confirmation}
	<ConfirmDialog
		open={true}
		title={confirmation.title(vmName)}
		message={confirmation.message(vmName)}
		confirmLabel={confirmation.confirmLabel()}
		cancelLabel={m['common.cancel']()}
		confirming={store.actionInFlight}
		testId="vm-action-confirm"
		onConfirm={confirmPending}
		onClose={() => (pending = null)}
	/>
{/if}

{#if store.entity !== null && !compact && !hideDelete}
	<CloneVmDialog bind:open={cloneOpen} cluster={store.entity.cluster} vmid={store.entity.vmid} sourceName={store.entity.name} leaseDays={store.entity.leaseDays} leaseGraceDays={store.entity.leaseGraceDays} />
{/if}

<!-- In header mode the page owns these (rendered once below the header); the
     compact console bar has no page to delegate to, so it keeps its own. -->
{#if compact}
	{#if store.actionError}
		<Alert data-testid="vm-action-error" class="mt-2">{store.actionError}</Alert>
	{/if}
	{#if store.actionInFlight && store.entity}
		<p role="status" aria-live="polite" class="sr-only" data-testid="vm-action-aria">
			{m['vms.detail.statusChanged']({ name: store.entity.name, status: store.entity.status })}
		</p>
	{/if}
{/if}
