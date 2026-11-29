/**
 * Bulk approve / revoke for the catalog tables. Acts on the rows matching
 * the current filters, skipping rows already in the target state, missing
 * (orphan) rows and templates whose disk cannot be read. The server has no
 * bulk endpoint, so this loops the per-item toggles one at a time.
 */
import type { AdminCatalogStore } from './admin-catalog.svelte';

export type BulkKind = 'nodes' | 'storages' | 'bridges' | 'isos' | 'templates';

export interface BulkTarget {
	/** Hosted VM count (nodes only) - revoking such a node blocks new VMs there. */
	vmCount: number;
	toggle: (enabled: boolean) => Promise<void>;
}

export interface BulkResult {
	done: number;
	failed: number;
}

interface Row {
	enabled: boolean;
	missing?: boolean;
}

function eligible(row: Row, enabled: boolean): boolean {
	return row.enabled !== enabled && row.missing !== true;
}

export function bulkTargets(store: AdminCatalogStore, kind: BulkKind, enabled: boolean): BulkTarget[] {
	switch (kind) {
		case 'nodes':
			return store.filteredNodes
				.filter((n) => eligible(n, enabled))
				.map((n) => ({ vmCount: n.vmCount, toggle: (e) => store.toggleNode(n.name, e) }));
		case 'storages':
			return store.filteredRealStorages
				.filter((s) => eligible(s, enabled))
				.map((s) => ({ vmCount: 0, toggle: (e) => store.toggleStorage(s.name, s.node, e) }));
		case 'bridges':
			return store.filteredBridges
				.filter((b) => eligible(b, enabled))
				.map((b) => ({ vmCount: 0, toggle: (e) => store.toggleBridge(b.node, b.name, e) }));
		case 'isos':
			return store.filteredIsos
				.filter((i) => eligible(i, enabled))
				.map((i) => ({ vmCount: 0, toggle: (e) => store.toggleISO(i.node, i.storage, i.file, e) }));
		case 'templates':
			// Matches the row switch: an unreadable disk can be revoked but not approved.
			return store.filteredTemplates
				.filter((t) => eligible(t, enabled) && !(enabled && t.diskUnreadable))
				.map((t) => ({ vmCount: 0, toggle: (e) => store.toggleTemplate(t.vmid, e) }));
	}
}

/** Runs every toggle in order; a failure is counted and the rest still run. */
export async function runBulk(targets: readonly BulkTarget[], enabled: boolean): Promise<BulkResult> {
	let done = 0;
	let failed = 0;
	for (const target of targets) {
		try {
			await target.toggle(enabled);
			done++;
		} catch {
			// The store already set toggleError for this row; keep going.
			failed++;
		}
	}
	return { done, failed };
}
