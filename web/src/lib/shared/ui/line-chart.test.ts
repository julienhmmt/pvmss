import { describe, expect, it } from 'vitest';
import { chartPoints, linePath, nearestPoint } from './line-chart';

describe('chartPoints', () => {
	it('returns no points for an empty series', () => {
		expect(chartPoints([], [])).toEqual([]);
	});

	it('measures height from zero, not from the lowest value', () => {
		expect(chartPoints([50, 100], [0, 1]).map((p) => p.y)).toEqual([0.5, 0]);
	});

	it('keeps a series below the floor low on the chart', () => {
		expect(chartPoints([1, 2], [0, 1], 10).map((p) => p.y)).toEqual([0.9, 0.8]);
	});

	it('draws an all-zero series on the baseline', () => {
		expect(chartPoints([0, 0], [0, 1]).map((p) => p.y)).toEqual([1, 1]);
	});

	it('spaces points by time, not by index', () => {
		expect(chartPoints([1, 1, 1], [0, 80, 100]).map((p) => p.x)).toEqual([0, 0.8, 1]);
	});

	it('never steps back when a sample carries an earlier time', () => {
		expect(chartPoints([1, 1, 1], [0, 100, 90]).map((p) => p.x)).toEqual([0, 1, 1]);
	});
});

describe('linePath', () => {
	it('is empty without points', () => {
		expect(linePath([])).toBe('');
	});

	it('joins the points', () => {
		expect(linePath([{ x: 0, y: 1 }, { x: 1, y: 0 }])).toBe('M0.00,100.00 L100.00,0.00');
	});

	it('draws a single point as a line across the chart', () => {
		expect(linePath([{ x: 1, y: 0.5 }])).toBe('M0.00,50.00 L100.00,50.00');
	});
});

describe('nearestPoint', () => {
	const points = [{ x: 0, y: 0 }, { x: 0.8, y: 0 }, { x: 1, y: 0 }];

	it('picks the closest point', () => {
		expect(nearestPoint(points, 0.3)).toBe(0);
		expect(nearestPoint(points, 0.85)).toBe(1);
		expect(nearestPoint(points, 2)).toBe(2);
	});

	it('is null without points', () => {
		expect(nearestPoint([], 0.5)).toBeNull();
	});
});
