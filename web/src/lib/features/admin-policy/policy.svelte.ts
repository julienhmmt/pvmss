import { get, post, put, ApiRequestError } from '#lib/shared/api/client.js';
import { AdminClusterStore } from '#lib/shared/admin-cluster.svelte.js';
import { getContext, setContext } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import { fetchQuotaOverrides, type QuotaOverride } from '#lib/features/quota-overrides/quota-overrides.js';

export interface Gabarit {
	maxSockets: number;
	maxCores: number;
	maxMemoryMB: number;
	maxDiskPerVmGb: number;
	maxDisksPerVm: number;
	maxNetworkCards: number;
	maxSnapshots: number;
	isolationVlanTag: number;
	vmidMin: number;
	vmidMax: number;
	leaseDays: number;
	leaseWarningDays: number;
	leaseGraceDays: number;
}

export interface Quota {
	maxPoolVcpus?: number;
	maxPoolMemoryMB?: number;
	maxVmPerUser: number;
}

export interface AdminPolicy {
	cluster: string;
	gabarit: Gabarit;
	quota: Quota;
}

export interface GabaritPatch {
	maxSockets?: number;
	maxCores?: number;
	maxMemoryMB?: number;
	maxDiskPerVmGb?: number;
	maxDisksPerVm?: number;
	maxNetworkCards?: number;
	maxSnapshots?: number;
	isolationVlanTag?: number;
	vmidMin?: number;
	vmidMax?: number;
	leaseDays?: number;
	leaseWarningDays?: number;
	leaseGraceDays?: number;
}

export interface AdminPolicyPatch {
	gabarit?: GabaritPatch;
	quota?: Partial<Quota>;
}

/** Export file kind tag and version; bump the version on a breaking change. */
export const POLICY_EXPORT_KIND = 'pvmss-policy';
export const POLICY_EXPORT_VERSION = 1;

/** Exports from before 1.3 lack the lease timings; the server then uses the shipped ones. */
type ExportedGabarit = Omit<Gabarit, 'leaseWarningDays' | 'leaseGraceDays'> & Pick<GabaritPatch, 'leaseWarningDays' | 'leaseGraceDays'>;

/** One cluster's policy as it travels through an export file. */
export interface PolicyExportItem {
	gabarit: ExportedGabarit;
	quota: Quota;
}

export interface PolicyImportOutcome {
	cluster: string;
	result: 'updated' | 'unchanged' | 'invalid' | 'failed';
	error?: string;
}

const GABARIT_FIELDS = [
	'maxSockets',
	'maxCores',
	'maxMemoryMB',
	'maxDiskPerVmGb',
	'maxDisksPerVm',
	'maxNetworkCards',
	'maxSnapshots',
	'isolationVlanTag',
	'vmidMin',
	'vmidMax',
	'leaseDays'
] as const;

/** Serialises the loaded policy to the export file content. */
export function buildPolicyExport(policy: AdminPolicy): string {
	return JSON.stringify(
		{ kind: POLICY_EXPORT_KIND, version: POLICY_EXPORT_VERSION, cluster: policy.cluster, gabarit: policy.gabarit, quota: policy.quota },
		null,
		2
	);
}

/** Parses an export file. Every limit must be present: a missing one would
 *  silently uncap that dimension. Ranges are validated by the server. */
export function parsePolicyExport(text: string): PolicyExportItem {
	const data: unknown = JSON.parse(text);
	if (typeof data !== 'object' || data === null) throw new Error(m['policy.importInvalidFile']());
	const file = data as { kind?: unknown; version?: unknown; gabarit?: unknown; quota?: unknown };
	if (file.kind !== POLICY_EXPORT_KIND || file.version !== POLICY_EXPORT_VERSION) throw new Error(m['policy.importInvalidFile']());
	if (!hasNumbers(file.gabarit, GABARIT_FIELDS) || !hasNumbers(file.quota, ['maxVmPerUser'])) {
		throw new Error(m['policy.importInvalidFile']());
	}
	return { gabarit: file.gabarit as ExportedGabarit, quota: file.quota as Quota };
}

function hasNumbers(value: unknown, fields: readonly string[]): boolean {
	return typeof value === 'object' && value !== null && fields.every((field) => Number.isInteger((value as Record<string, unknown>)[field]));
}

/** Manages server-owned global gabarit, quota, and YAML policy data. */
export class AdminPolicyStore extends AdminClusterStore {
	policy = $state.raw<AdminPolicy | null>(null);
	saving = $state.raw(false);
	saveError = $state.raw<string | null>(null);
	saved = $state.raw(false);
	cluster = $state('');
	/** Per-pool caps on the selected cluster; they sit beside the global quota. */
	overrides = $state.raw<QuotaOverride[]>([]);
	overridesError = $state.raw<string | null>(null);

	async load(): Promise<void> {
		await this.loadForCluster(
			m['policy.loadError'],
			(cluster) => get<AdminPolicy>(`/api/v1/admin/policy?cluster=${cluster}`),
			(policy, isCurrent) => {
				this.policy = policy;
				return this.loadOverrides(isCurrent);
			}
		);
	}

	/** Reads the cluster's overrides; a failure is shown beside the policy, not instead of it. */
	private async loadOverrides(isCurrent: () => boolean): Promise<void> {
		if (this.cluster === '') {
			this.overrides = [];
			return;
		}
		try {
			const overrides = await fetchQuotaOverrides(this.cluster);
			if (!isCurrent()) return;
			this.overrides = overrides;
			this.overridesError = null;
		} catch (error: unknown) {
			if (!isCurrent()) return;
			this.overrides = [];
			this.overridesError = error instanceof ApiRequestError ? error.message : m['policy.overrides.loadError']();
		}
	}

	async save(patch: AdminPolicyPatch): Promise<void> {
		this.saving = true;
		this.saveError = null;
		this.saved = false;
		try {
			this.policy = await put<AdminPolicy>('/api/v1/admin/policy', { cluster: this.cluster, ...patch });
			this.saved = true;
		} catch (error: unknown) {
			this.saveError = error instanceof ApiRequestError ? error.message : m['policy.saveError']();
			throw error;
		} finally {
			this.saving = false;
		}
	}

	/** Writes the exported policy to every target cluster and reloads the
	 *  cluster on screen; the per-cluster report is returned for the dialog. */
	async importPolicy(clusters: string[], item: PolicyExportItem): Promise<PolicyImportOutcome[] | null> {
		this.saving = true;
		this.saveError = null;
		this.saved = false;
		try {
			const outcomes = await post<PolicyImportOutcome[]>('/api/v1/admin/policy/import', {
				clusters,
				gabarit: item.gabarit,
				quota: item.quota
			});
			await this.load();
			return outcomes;
		} catch (error: unknown) {
			this.saveError = error instanceof ApiRequestError ? error.message : m['policy.importError']();
			return null;
		} finally {
			this.saving = false;
		}
	}

	async retryConnection(): Promise<void> {
		try {
			await post('/api/v1/cluster/refresh');
		} catch {
			// Ignore; the next load will surface the current state.
		}
		await this.load();
	}
}

const POLICY_CONTEXT_KEY = Symbol('admin-policy');

export function setAdminPolicyContext(): AdminPolicyStore {
	const store = new AdminPolicyStore();
	setContext(POLICY_CONTEXT_KEY, store);
	return store;
}

export function getAdminPolicyContext(): AdminPolicyStore {
	return getContext<AdminPolicyStore>(POLICY_CONTEXT_KEY);
}
