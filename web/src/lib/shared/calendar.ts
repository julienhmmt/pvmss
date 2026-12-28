import { getLocale } from '#lib/paraglide/runtime.js';

const DAYS_PER_WEEK = 7;
const WEEKS_SHOWN = 6;
const LAST_MINUTE = 59;

/** Sunday for English, whose dates read mm/dd; Monday for the other languages. */
export function firstWeekday(): 0 | 1 {
	return getLocale() === 'en' ? 0 : 1;
}

/** Six full weeks around `month`, so the grid keeps its height. */
export function monthWeeks(month: Date): Date[][] {
	const year = month.getFullYear();
	const index = month.getMonth();
	const lead = (new Date(year, index, 1).getDay() - firstWeekday() + DAYS_PER_WEEK) % DAYS_PER_WEEK;
	return Array.from({ length: WEEKS_SHOWN }, (_, week) =>
		Array.from({ length: DAYS_PER_WEEK }, (_, day) => new Date(year, index, 1 - lead + week * DAYS_PER_WEEK + day))
	);
}

/** `date` moved by whole days, at the same local time. */
export function addDays(date: Date, days: number): Date {
	return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days, date.getHours(), date.getMinutes());
}

/** `date` moved by whole months, kept in the month it lands on (31 January + 1 is 28 February). */
export function addMonths(date: Date, months: number): Date {
	const lastDay = new Date(date.getFullYear(), date.getMonth() + months + 1, 0).getDate();
	return new Date(date.getFullYear(), date.getMonth() + months, Math.min(date.getDate(), lastDay), date.getHours(), date.getMinutes());
}

export function isSameDay(a: Date, b: Date): boolean {
	return a.toDateString() === b.toDateString();
}

/** The day of `day` at the time of `time`. */
export function withTime(day: Date, time: Date): Date {
	return new Date(day.getFullYear(), day.getMonth(), day.getDate(), time.getHours(), time.getMinutes());
}

/** The next full hour: a sensible start for something being planned. */
export function nextHour(now: Date = new Date()): Date {
	return new Date(now.getFullYear(), now.getMonth(), now.getDate(), now.getHours(), LAST_MINUTE + 1);
}
