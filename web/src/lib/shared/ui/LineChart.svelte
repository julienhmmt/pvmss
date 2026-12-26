<script lang="ts">
	/**
	 * LineChart - a small, dependency-free line chart that fills the width and
	 * height given by its class. The SVG stretches, so the marker is HTML and
	 * keeps its shape. `active` is the index under the pointer: bind it to share
	 * one reading between several charts of the same samples.
	 */
	import { chartPoints, linePath, nearestPoint } from './line-chart';

	interface Props {
		values: number[];
		/** Epoch milliseconds, one per value. */
		times: number[];
		label: string;
		/** Lowest value the top of the chart may stand for. */
		floor?: number;
		active?: number | null;
		class?: string;
	}

	let { values, times, label, floor = 0, active = $bindable(null), class: className = 'h-20 w-full' }: Props = $props();

	const points = $derived(chartPoints(values, times, floor));
	const path = $derived(linePath(points));
	const marker = $derived(active === null ? undefined : points[active]);

	function track(event: PointerEvent & { currentTarget: HTMLElement }): void {
		const box = event.currentTarget.getBoundingClientRect();
		active = nearestPoint(points, (event.clientX - box.left) / box.width);
	}
</script>

<div
	class="relative border-b border-border text-primary {className}"
	role="img"
	aria-label={label}
	data-testid="line-chart"
	onpointerdown={track}
	onpointermove={track}
	onpointerleave={() => (active = null)}
	onpointercancel={() => (active = null)}
>
	<svg viewBox="0 0 100 100" preserveAspectRatio="none" class="absolute inset-0 size-full overflow-visible" aria-hidden="true">
		{#if path}
			<path d="{path} L100,100 L0,100 Z" fill="currentColor" fill-opacity="0.1" />
			<path d={path} fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke" />
		{/if}
	</svg>
	{#if marker}
		<span class="pointer-events-none absolute inset-y-0 w-px -translate-x-1/2 bg-muted-foreground-subtle/50" style:left="{marker.x * 100}%"></span>
		<span
			class="pointer-events-none absolute size-2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-primary ring-2 ring-card"
			style:left="{marker.x * 100}%"
			style:top="{marker.y * 100}%"
		></span>
	{/if}
</div>
