<script lang="ts">
	/**
	 * VmMetricsRow - CPU/memory/disk/network charts for the Overview tab. The
	 * four charts share one pointer reading, so a peak can be compared across them. History is fetched once on mount;
	 * live ticks stream over SSE while the VM is running and merge onto the
	 * same series without disturbing the selected range.
	 */
	import { onMount } from 'svelte';
	import { getVmDetailContext } from './detail.svelte';
	import { MetricsStore, type MetricsRange } from './metrics.svelte';
	import { formatMetricPercent, formatMetricRate, formatMetricSize, metricLast, metricPeak } from './metrics.js';
	import Alert from '#lib/shared/ui/Alert.svelte';
	import Card from '#lib/shared/ui/Card.svelte';
	import LineChart from '#lib/shared/ui/LineChart.svelte';
	import Skeleton from '#lib/shared/ui/Skeleton.svelte';
	import { formatDateTime, formatTime } from '#lib/shared/format-date.js';
	import { m } from '#lib/paraglide/messages.js';

	import { get } from '#lib/shared/api/client.js';
	import { getLocale } from '#lib/paraglide/runtime.js';

	interface Sizing {
		cores?: number;
		currentCores?: number;
		cpu99?: number;
		peakCpu?: number;
		memoryGB?: number;
		currentGB?: number;
		peakGB?: number;
	}

	let { onHardware }: { onHardware: (() => void) | undefined } = $props();
	let ready = $state(false);
	const number = (value = 0) => new Intl.NumberFormat(getLocale(), { maximumFractionDigits: 1, roundingMode: 'ceil' }).format(value);

	const detail = getVmDetailContext();
	const isRunning = $derived(detail.entity?.status === 'running');
	const store = new MetricsStore(detail.cluster, detail.vmid, () => isRunning);

	onMount(() => {
		void store.loadHistory().then(() => { ready = true; });
	});

	$effect(() => {
		if (isRunning) {
			store.connect();
		} else {
			store.disconnect();
		}

		return () => {
			store.disconnect();
		};
	});

	const ranges: { value: MetricsRange; label: () => string }[] = [
		{ value: 'hour', label: () => m['vms.detail.metricsRangeHour']() },
		{ value: 'day', label: () => m['vms.detail.metricsRangeDay']() },
		{ value: 'week', label: () => m['vms.detail.metricsRangeWeek']() }
	];

	/** An idle machine stays near the baseline: noise under these never fills a chart. */
	const cpuFloor = 10;
	const rateFloor = 100 * 1024;

	let active = $state<number | null>(null);
	const times = $derived(store.samples.map((s) => Date.parse(s.timestamp)));

	/** The hour view stays within a day; the others need the date. */
	function timeLabel(index: number): string {
		const timestamp = store.samples.at(index)?.timestamp;
		if (!timestamp) return '';
		return store.range === 'hour' ? formatTime(timestamp) : formatDateTime(timestamp, 'short');
	}

	const cpuValues = $derived(store.samples.map((s) => s.cpuPercent));
	const memoryValues = $derived(store.samples.map((s) => s.memoryUsedBytes));
	const diskValues = $derived(store.samples.map((s) => s.diskReadBytesPerSec + s.diskWriteBytesPerSec));
	const netValues = $derived(store.samples.map((s) => s.netInBytesPerSec + s.netOutBytesPerSec));
</script>

<Card
	pad="lg"
	aria-labelledby="metrics-heading"
	data-testid="vm-metrics-row"
>
	<div class="flex flex-wrap items-center justify-between gap-3">
		<div class="flex flex-wrap items-center gap-2">
			<h2 id="metrics-heading" class="text-lg font-semibold">
				{m['vms.detail.metricsHeading']()}
			</h2>
			{#if store.streamState === 'reconnecting'}
				<span class="text-xs text-warning-soft-foreground" data-testid="vm-metrics-stream-reconnecting">
					{m['vms.detail.metricsStreamReconnecting']()}
				</span>
			{:else if store.streamState === 'error'}
				<span class="text-xs text-destructive-soft-foreground" data-testid="vm-metrics-stream-error">
					{m['vms.detail.metricsStreamError']()}
				</span>
			{:else if store.streamState === 'connected'}
				<!-- Status words use the soft-foreground text tokens: the fill colors (text-success, ...) are for dots and stay under AA as 12px text. -->
				<span class="text-xs text-success-soft-foreground" data-testid="vm-metrics-stream-live">
					{m['vms.detail.metricsStreamLive']()}
				</span>
			{/if}
		</div>
		{#if isRunning}
		<div class="inline-flex rounded-control border border-border" role="group" aria-label={m['vms.detail.metricsRangeLabel']()}>
			{#each ranges as r (r.value)}
				<button
					type="button"
					class="px-2.5 py-1.5 text-xs font-semibold first:rounded-l-[var(--radius-control)] last:rounded-r-[var(--radius-control)] {store.range === r.value
						? 'bg-primary-solid text-primary-foreground'
						: 'hover:bg-muted'}"
					aria-pressed={store.range === r.value}
					onclick={() => void store.setRange(r.value)}
					data-testid="vm-metrics-range-{r.value}"
				>
					{r.label()}
				</button>
			{/each}
		</div>
		{/if}
	</div>

	{#if !isRunning}
		<p class="mt-4 text-sm text-muted-foreground" data-testid="vm-metrics-stopped">{m['vms.detail.metrics.stoppedNote']()}</p>
	{:else if store.error}
		<Alert data-testid="vm-metrics-error" class="mt-4">{store.error}</Alert>
	{:else if store.loading && store.samples.length === 0}
		<div class="@container mt-5" data-testid="vm-metrics-loading">
			<div class="grid gap-4 @lg:grid-cols-2">
				{#each { length: 4 }, index (index)}
					<Skeleton class="h-48 w-full" />
				{/each}
			</div>
		</div>
	{:else}
		{#snippet metricTile(title: string, values: number[], format: (value: number | null) => string, key: string, floor: number)}
			{const peak = $derived(m['vms.detail.metricsPeak']({ value: format(metricPeak(values)) }))}
			{const reading = $derived(active === null ? undefined : values[active])}
			<div class="min-w-0 rounded-lg bg-muted/40 p-4">
				<h3 class="text-xs text-muted-foreground">{title}</h3>
				<div class="mt-1 flex flex-wrap items-baseline justify-between gap-x-3 whitespace-nowrap tabular-nums">
					<p class="text-lg font-semibold" data-testid="vm-metrics-{key}-current">{format(reading ?? metricLast(values))}</p>
					{#if values.length > 0}
						<p class="text-xs text-muted-foreground-subtle" data-testid="vm-metrics-{key}-peak">
							{active === null || reading === undefined ? peak : timeLabel(active)}
						</p>
					{/if}
				</div>
				<LineChart {values} {times} {floor} bind:active label="{title}: {format(metricLast(values))}, {peak}" class="mt-3 h-20 w-full" />
				<div class="mt-1.5 flex justify-between gap-3 text-xs whitespace-nowrap text-muted-foreground-subtle tabular-nums">
					<span>{timeLabel(0)}</span>
					<span>{timeLabel(-1)}</span>
				</div>
			</div>
		{/snippet}
		<!-- The card, not the window, decides: the details panel beside it takes 300px. -->
		<div class="@container mt-5" data-testid="vm-metrics-charts">
			<div class="grid gap-4 @lg:grid-cols-2">
				{@render metricTile(m['common.cpu'](), cpuValues, formatMetricPercent, 'cpu', cpuFloor)}
				{@render metricTile(m['common.memory'](), memoryValues, formatMetricSize, 'memory', 0)}
				{@render metricTile(m['vms.detail.metricsDiskIO'](), diskValues, formatMetricRate, 'disk', rateFloor)}
				{@render metricTile(m['vms.detail.metricsNetworkIO'](), netValues, formatMetricRate, 'net', rateFloor)}
			</div>
		</div>
		{#if ready && isRunning && detail.entity}
			{#key [detail.entity.cpuCores, detail.entity.memoryTotal].join('/')}
				{#await get<Sizing>(`/api/v1/vms/${encodeURIComponent(detail.cluster)}/${detail.vmid}/sizing`) then hint}
					{#if hint.cores || hint.memoryGB}
						<p class="mt-4 text-sm text-muted-foreground" data-testid="vm-sizing">
							{#if hint.cores}
								{m['vms.detail.sizingCpu']({ used: number(hint.cpu99), total: number(hint.currentCores), target: hint.cores })}
								{#if hint.peakCpu}{m['vms.detail.sizingPeak']({ peak: number(hint.peakCpu) })}{/if}
							{/if}
							{#if hint.memoryGB}
								{m['vms.detail.sizingRam']({ used: number(hint.peakGB), total: number(hint.currentGB), target: hint.memoryGB })}
							{/if}
							{#if onHardware}
								<button type="button" class="underline" onclick={onHardware}>{m['vms.detail.sizingAction']()}</button>
								{m['vms.detail.sizingRestart']()}
							{/if}
						</p>
					{/if}
				{:catch}
					<!-- A missing suggestion should not interrupt the charts. -->
				{/await}
			{/key}
		{/if}
	{/if}
</Card>
