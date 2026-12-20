import { get, post, put } from '#lib/shared/api/client.js';

export interface Realm {
	name: string;
	type: string;
	enabled: boolean;
	unavailable: boolean;
	locked: boolean;
	users: number;
	sessions: number;
	/** -1 when the cluster could not be read. */
	vms: number;
}

export interface RealmList {
	migrationPending: boolean;
	discoveryFailed: boolean;
	realms: Realm[];
}

export type GrantStatus = 'approved' | 'pending' | 'orphaned' | 'account_disabled' | 'unverifiable';

export interface RealmGrant {
	pool: string;
	username: string;
	vms: number;
	grantedAt: string;
	status: GrantStatus;
}

function base(cluster: string): string {
	return `/api/v1/admin/clusters/${encodeURIComponent(cluster)}/realms`;
}

function one(cluster: string, realm: string): string {
	return `${base(cluster)}/${encodeURIComponent(realm)}`;
}

export const fetchRealms = (cluster: string) => get<RealmList>(base(cluster));
export const switchRealm = (cluster: string, realm: string, enabled: boolean) => put(one(cluster, realm), { enabled });
export const requireReview = (cluster: string, realm: string) => post(`${one(cluster, realm)}/review`);
export const fetchGrants = (cluster: string, realm: string) => get<RealmGrant[]>(`${one(cluster, realm)}/grants`);
export const approveGrant = (cluster: string, realm: string, pool: string) =>
	post(`${one(cluster, realm)}/grants/${encodeURIComponent(pool)}/approve`, { confirmOwnership: true });
