import { afterEach, describe, expect, it, vi } from 'vitest';
import { addDays, addMonths, firstWeekday, isSameDay, monthWeeks, nextHour, withTime } from './calendar.js';

let locale = 'en';
vi.mock('#lib/paraglide/runtime.js', () => ({ getLocale: () => locale }));

describe('calendar', () => {
	afterEach(() => (locale = 'en'));

	it('starts weeks on Sunday in English and on Monday elsewhere', () => {
		// 1 January 2027 is a Friday.
		expect(firstWeekday()).toBe(0);
		expect(monthWeeks(new Date(2027, 0, 15))[0]![0]).toEqual(new Date(2026, 11, 27));
		locale = 'fr';
		expect(monthWeeks(new Date(2027, 0, 15))[0]![0]).toEqual(new Date(2026, 11, 28));
	});

	it('always shows six weeks that contain the whole month', () => {
		for (let month = 0; month < 12; month++) {
			const days = monthWeeks(new Date(2027, month, 1)).flat();
			expect(days).toHaveLength(42);
			expect(days.filter((day) => day.getMonth() === month)).toHaveLength(new Date(2027, month + 1, 0).getDate());
		}
	});

	it('moves by days and months without overflowing a short month', () => {
		expect(addDays(new Date(2026, 11, 31, 20, 5), 1)).toEqual(new Date(2027, 0, 1, 20, 5));
		expect(addMonths(new Date(2027, 0, 31, 8), 1)).toEqual(new Date(2027, 1, 28, 8));
		expect(addMonths(new Date(2027, 0, 31), -1)).toEqual(new Date(2026, 11, 31));
	});

	it('combines a day with a time and rounds up to the next hour', () => {
		expect(withTime(new Date(2027, 0, 2), new Date(2020, 5, 5, 14, 30))).toEqual(new Date(2027, 0, 2, 14, 30));
		expect(nextHour(new Date(2026, 11, 31, 23, 10))).toEqual(new Date(2027, 0, 1, 0, 0));
		expect(isSameDay(new Date(2027, 0, 2, 1), new Date(2027, 0, 2, 23))).toBe(true);
		expect(isSameDay(new Date(2027, 0, 2), new Date(2027, 1, 2))).toBe(false);
	});
});
