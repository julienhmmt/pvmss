import { getLocale } from '#lib/paraglide/runtime.js';

/**
 * Sizes are binary (1 GB = 1024 MB), like the values Proxmox takes, and are
 * labelled GB in every language but French, which writes Go. Every size on
 * screen goes through here so one page never mixes GiB, GB and Go.
 */
type SizeUnit = 'B' | 'KB' | 'MB' | 'GB' | 'TB';

const UNITS: readonly SizeUnit[] = ['B', 'KB', 'MB', 'GB', 'TB'];
const FRENCH_UNITS: Record<SizeUnit, string> = { B: 'o', KB: 'Ko', MB: 'Mo', GB: 'Go', TB: 'To' };

export function sizeUnit(unit: SizeUnit): string {
	return getLocale() === 'fr' ? FRENCH_UNITS[unit] : unit;
}

/** "1.5 GB", "1,5 Go": at most one decimal, none when it is zero. */
function formatSize(value: number, unit: SizeUnit, minimumFractionDigits = 0): string {
	const number = new Intl.NumberFormat(getLocale(), { minimumFractionDigits, maximumFractionDigits: 1, useGrouping: false }).format(value);
	return `${number} ${sizeUnit(unit)}`;
}

export function formatGB(gigabytes: number): string {
	return formatSize(gigabytes, 'GB');
}

export function formatMB(megabytes: number): string {
	return formatSize(megabytes, 'MB');
}

/**
 * Formats a number of bytes into a human-readable string, always with one decimal.
 */
export function formatBytes(bytes: number): string {
	let value = bytes;
	let unitIndex = 0;
	while (value >= 1024 && unitIndex < UNITS.length - 1) {
		value /= 1024;
		unitIndex += 1;
	}
	return formatSize(value, UNITS[unitIndex]!, 1);
}

/** "8 GB", "1.5 GB", "512 MB" - for lines with no room for formatBytes' fixed decimal. */
export function compactBytes(bytes: number): string {
	const gigabytes = bytes / 1024 ** 3;
	return gigabytes >= 1 ? formatGB(gigabytes) : formatMB(Math.round(bytes / 1024 ** 2));
}

/** Share of total used, as a whole percent capped at 100 (0 when total is 0). */
export function usagePercent(used: number, total: number): number {
	if (total <= 0) return 0;
	return Math.min(100, Math.round((used / total) * 100));
}
