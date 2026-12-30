import { m } from '#lib/paraglide/messages.js';
import type { WebhookFormat } from './webhook.svelte';

export const formatLabels: Record<WebhookFormat, () => string> = {
	json: m['admin.webhook.format.json'],
	slack: () => 'Slack',
	teams: () => 'Microsoft Teams',
	discord: () => 'Discord'
};

const eventLabels: Record<string, () => string> = {
	'quota_request.created': m['admin.webhook.event.quotaRequested'],
	'quota_request.decided': m['admin.webhook.event.quotaDecided'],
	'snapshot.failed': m['admin.webhook.event.snapshotFailed'],
	'cluster.unreachable': m['admin.webhook.event.clusterUnreachable'],
	'lease.expiring': m['admin.webhook.event.leaseExpiring'],
	'lease.expired': m['admin.webhook.event.leaseExpired']
};

/** An event the interface does not know yet keeps its code. */
export function eventLabel(event: string): string {
	return eventLabels[event]?.() ?? event;
}
