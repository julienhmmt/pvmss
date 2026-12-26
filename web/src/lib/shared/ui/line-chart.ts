/** A point on the chart, as fractions of its width and height (0,0 is top left). */
export interface ChartPoint {
	x: number;
	y: number;
}

/**
 * Places a series on the chart. The vertical axis runs from zero to the peak,
 * or to `floor` when the peak is lower, so an idle machine reads as idle
 * instead of having its noise stretched to the full height. The horizontal
 * axis follows `times` (epoch ms), since samples are not evenly spaced.
 */
export function chartPoints(values: number[], times: number[], floor = 0): ChartPoint[] {
	const top = Math.max(floor, ...values);

	// History and live samples come from two clocks: never step back in time.
	let latest = -Infinity;
	const ordered = values.map((_, index) => (latest = Math.max(latest, times[index] ?? latest)));
	const start = ordered[0] ?? 0;
	const span = latest - start;

	return values.map((value, index) => ({
		x: span > 0 ? ((ordered[index] ?? start) - start) / span : 1,
		y: top > 0 ? 1 - Math.max(0, value) / top : 1
	}));
}

/** SVG path data for the line, in a 100 by 100 viewBox. A lone point spans the full width. */
export function linePath(points: ChartPoint[]): string {
	const [first] = points;
	if (!first) return '';
	const drawn = points.length === 1 ? [{ x: 0, y: first.y }, first] : points;
	return drawn.map(({ x, y }, index) => `${index === 0 ? 'M' : 'L'}${(x * 100).toFixed(2)},${(y * 100).toFixed(2)}`).join(' ');
}

/** Index of the point closest to a horizontal position (0 to 1), or null without points. */
export function nearestPoint(points: ChartPoint[], x: number): number | null {
	let nearest: number | null = null;
	let distance = Infinity;
	points.forEach((point, index) => {
		const d = Math.abs(point.x - x);
		if (d < distance) {
			nearest = index;
			distance = d;
		}
	});
	return nearest;
}
