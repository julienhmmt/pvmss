import { resolve } from '$app/paths';
import { m } from '#lib/paraglide/messages.js';

/** One thing an administrator should act on, computed by the server. */
export interface DashboardAlert {
	kind:
		| 'cluster_unreachable'
		| 'node_offline'
		| 'node_incomplete'
		| 'node_unadopted_vms'
		| 'node_cpu'
		| 'node_memory'
		| 'storage_full'
		| 'pool_at_quota'
		| 'quota_requests_pending'
		| 'snapshot_schedule_failed'
		| 'leases_expiring';
	severity: 'critical' | 'warning' | 'info';
	cluster: string;
	clusterKey?: string;
	subject?: string;
	percent?: number;
	used?: number;
	limit?: number;
	/** How many nodes a grouped node_unadopted_vms row stands for. */
	nodes?: number;
	/** First missing readiness code of a node_incomplete alert. */
	detail?: string;
}

/** Whether any alert needs action; info-only lists hide the attention panel. */
export function hasActionableAlerts(alerts: readonly DashboardAlert[]): boolean {
	return alerts.some((alert) => alert.severity !== 'info');
}

/** One row per cluster for the unadopted machines instead of one per node: the
 * rows all lead to the same page and would bury the outages. Order is kept. */
export function groupAlerts(alerts: readonly DashboardAlert[]): DashboardAlert[] {
	const grouped: DashboardAlert[] = [];
	for (const alert of alerts) {
		const index =
			alert.kind === 'node_unadopted_vms'
				? grouped.findIndex((other) => other.kind === alert.kind && (other.clusterKey ?? other.cluster) === (alert.clusterKey ?? alert.cluster))
				: -1;
		const first = grouped[index];
		if (first === undefined) grouped.push(alert);
		else grouped[index] = { ...first, used: (first.used ?? 0) + (alert.used ?? 0), nodes: (first.nodes ?? 1) + 1 };
	}
	return grouped;
}

export function withQuery(path: string, query: Record<string, string>): string {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(query)) {
		if (value !== '') params.set(key, value);
	}
	const qs = params.toString();
	return qs === '' ? path : `${path}?${qs}`;
}

// Where each missing readiness item is approved.
const INCOMPLETE_FIX_PAGE: Record<string, '/admin/storages' | '/admin/bridges' | '/admin/isos'> = {
	storage: '/admin/storages',
	bridge: '/admin/bridges',
	iso_or_template: '/admin/isos'
};

/** The URL where the alert's cause is fixed. Node alerts deep-link to the
 * node detail page; storage and pool alerts land on the matching admin list
 * with a ?cluster (and ?search) hint so it opens already filtered. */
export function alertHref(alert: DashboardAlert): string {
	const clusterKey = alert.clusterKey ?? alert.cluster;
	switch (alert.kind) {
		case 'node_offline':
		case 'node_cpu':
		case 'node_memory':
			return withQuery(resolve('/admin/nodes/[cluster]/[node]', { cluster: clusterKey, node: alert.subject ?? '' }), { from: 'dashboard' });
		case 'node_incomplete':
			return withQuery(resolve(INCOMPLETE_FIX_PAGE[alert.detail ?? ''] ?? '/admin/storages'), { cluster: clusterKey });
		case 'node_unadopted_vms':
			return withQuery(resolve('/admin/recovery'), { cluster: clusterKey });
		case 'cluster_unreachable':
			return withQuery(resolve('/admin/clusters/[name]', { name: clusterKey }), { tab: 'connection' });
		case 'storage_full':
			return withQuery(resolve('/admin/storages'), { cluster: clusterKey, search: alert.subject ?? '' });
		case 'pool_at_quota':
			return withQuery(resolve('/admin/policy'), { cluster: clusterKey });
		case 'quota_requests_pending':
			return resolve('/admin/quota-requests');
		case 'leases_expiring':
			return withQuery(resolve('/admin/vms'), { cluster: clusterKey, lease: 'expiring', sortBy: 'expiry' });
		case 'snapshot_schedule_failed':
			return withQuery(resolve('/vms/[cluster]/[vmid]', { cluster: clusterKey, vmid: alert.subject ?? '' }), { tab: 'snapshots' });
	}
}

export function alertMessage(alert: DashboardAlert): string {
	const subject = alert.subject ?? '';
	const percent = alert.percent ?? 0;
	switch (alert.kind) {
		case 'cluster_unreachable':
			return m['admin.dashboard.alert.clusterUnreachable']({ cluster: alert.cluster });
		case 'node_offline':
			return m['admin.dashboard.alert.nodeOffline']({ subject });
		case 'node_incomplete':
			return m['admin.dashboard.alert.nodeIncomplete']({ subject });
		case 'node_unadopted_vms':
			if (alert.nodes !== undefined) return m['admin.dashboard.alert.nodesUnadoptedVMs']({ nodes: alert.nodes, count: alert.used ?? 0 });
			return m['admin.dashboard.alert.nodeUnadoptedVMs']({ subject, count: alert.used ?? 0 });
		case 'node_cpu':
			return m['admin.dashboard.alert.nodeCpu']({ subject, percent });
		case 'node_memory':
			return m['admin.dashboard.alert.nodeMemory']({ subject, percent });
		case 'storage_full':
			return m['admin.dashboard.alert.storageFull']({ subject, percent });
		case 'pool_at_quota':
			return m['admin.dashboard.alert.poolAtQuota']({
				subject,
				used: alert.used ?? 0,
				limit: alert.limit ?? 0
			});
		case 'quota_requests_pending':
			return m['admin.dashboard.alert.quotaRequestsPending']({ count: alert.used ?? 0 });
		case 'leases_expiring':
			return m['admin.dashboard.alert.leasesExpiring']({ count: alert.used ?? 0 });
		case 'snapshot_schedule_failed':
			return m['admin.dashboard.alert.snapshotScheduleFailed']({ subject });
	}
}

/** Bar tone for a usage percentage, on the storage alert thresholds. */
export function usageTone(percent: number): 'success' | 'warning' | 'destructive' {
	if (percent >= 95) return 'destructive';
	if (percent >= 85) return 'warning';
	return 'success';
}
