<script lang="ts">
	/**
	 * LeaseNotice - a lease that needs attention: what happens and when, with
	 * the button that extends it on the spot. `detailed` gives the full
	 * explanation (machine page); otherwise one line (rows).
	 */
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import Button from '#lib/shared/ui/Button.svelte';
	import CalendarIcon from '#lib/shared/ui/icons/CalendarIcon.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { getChromeContext } from '#lib/features/chrome/chrome.svelte.js';
	import { formatDate } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';
	import { extendVmLease, leaseBanner, leaseLabel, type VmLease } from './lease';

	interface Props {
		machine: { cluster: string; vmid: number; name: string };
		lease: VmLease;
		detailed?: boolean;
		canExtend?: boolean;
		onExtended: (lease: VmLease) => void;
	}

	let { machine, lease, detailed = false, canExtend = true, onExtended }: Props = $props();

	const toast = getToastContext();
	const chrome = getChromeContext();

	let inFlight = $state(false);

	async function extend(): Promise<void> {
		if (inFlight) return;
		inFlight = true;
		try {
			const next = await extendVmLease(machine.cluster, machine.vmid);
			chrome?.notifications?.dropLease(machine.cluster, machine.vmid);
			toast.success(m['vms.lease.extended']({ name: machine.name, date: formatDate(next.expiresAt) }));
			onExtended(next);
		} catch (cause: unknown) {
			toast.error(cause instanceof ApiRequestError ? cause.message : m['vms.lease.errorExtend']());
		} finally {
			inFlight = false;
		}
	}
</script>

<div class="flex flex-wrap items-center gap-x-3 gap-y-2" data-testid="lease-notice" data-stage={lease.stage}>
	{#if detailed}
		<p class="min-w-0 flex-1 basis-64">{leaseBanner(lease)}</p>
	{:else}
		<p class="flex min-w-0 items-center gap-1.5 text-xs font-medium text-warning-soft-foreground">
			<CalendarIcon class="h-3.5 w-3.5 shrink-0" />
			{leaseLabel(lease)}
		</p>
	{/if}
	{#if canExtend}
		<Button
			variant="secondary"
			size="sm"
			loading={inFlight}
			aria-label={m['vms.lease.extendFor']({ name: machine.name })}
			onclick={() => void extend()}
			data-testid="lease-extend"
		>
			{m['vms.lease.extend']()}
		</Button>
	{/if}
</div>
