import { m } from '#lib/paraglide/messages.js';
import { formatTime } from '#lib/shared/format-date.js';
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

const PROVIDER_LABEL = { pve: 'Proxmox', local: 'Local', oidc: 'SSO', bootstrap: 'Bootstrap' } as const;

/** Multi-line hover text for the header cluster pill. */
export function clusterTooltip(input: {
	name: string;
	cluster: string;
	severity: Severity;
	counts: { unreachable: number; total: number } | null;
	user: string;
	provider: keyof typeof PROVIDER_LABEL;
	pool: string;
	checkedAt: string | undefined;
}): string {
	const checked = input.checkedAt ? new Date(input.checkedAt) : null;
	const lines = [
		input.name,
		...(input.cluster !== input.name ? [m['chrome.cluster.tipId']({ cluster: input.cluster })] : []),
		statusWord(input.severity) + (input.counts && input.counts.unreachable > 0 ? ` - ${m['chrome.cluster.tipUnreachable'](input.counts)}` : ''),
		m['chrome.cluster.tipUser']({ user: input.user, provider: PROVIDER_LABEL[input.provider] ?? input.provider }),
		...(input.pool ? [m['chrome.cluster.tipPool']({ pool: input.pool })] : []),
		...(checked && !Number.isNaN(checked.getTime()) ? [m['chrome.cluster.tipChecked']({ time: formatTime(checked) })] : [])
	];
	return lines.join('\n');
}
