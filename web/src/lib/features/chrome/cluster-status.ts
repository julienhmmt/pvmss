import { m } from '#lib/paraglide/messages.js';
import type { Severity } from './status.svelte';

/** Dot colour for the cluster pill; the word from statusWord() carries the meaning. */
export const STATUS_DOT: Record<Severity, string> = {
	none: 'bg-success',
	info: 'bg-success',
	degraded: 'bg-warning',
	unhealthy: 'bg-destructive',
	unknown: 'bg-muted-foreground-subtle'
};

export function statusWord(severity: Severity): string {
	switch (severity) {
		case 'degraded':
			return m['chrome.cluster.statusDegraded']();
		case 'unhealthy':
			return m['chrome.cluster.statusUnavailable']();
		case 'unknown':
			return m['chrome.cluster.statusUnknown']();
		default:
			return m['chrome.cluster.statusHealthy']();
	}
}
