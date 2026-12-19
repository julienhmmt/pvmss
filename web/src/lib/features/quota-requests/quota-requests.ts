import { get, post } from '#lib/shared/api/client.js';

/** A quota increase request as the server returns it. */
export interface QuotaRequest {
	id: number;
	requester: string;
	cluster: string;
	pool: string;
	currentQuota: number;
	requestedQuota: number;
	reason: string;
	status: 'pending' | 'approved' | 'denied';
	decidedBy: string;
	decidedAt: string;
	createdAt: string;
	grantedQuota: number;
	adminComment: string;
}

/** The requester's most recent request on their own pool, or null. */
export async function fetchMyQuotaRequest(): Promise<QuotaRequest | null> {
	const response = await get<{ request: QuotaRequest | null }>('/api/v1/quota-requests/mine');
	return response.request;
}

/** Files a request. The server takes the cluster and pool from the session. */
export function submitQuotaRequest(requestedQuota: number, reason: string): Promise<QuotaRequest> {
	return post<QuotaRequest>('/api/v1/quota-requests', { requestedQuota, reason });
}

/** Lists requests for the admin inbox. */
export async function fetchAdminQuotaRequests(status: 'pending' | 'approved' | 'denied' | 'all' = 'pending'): Promise<QuotaRequest[]> {
	const response = await get<{ requests: QuotaRequest[] }>(`/api/v1/admin/quota-requests?status=${status}`);
	return response.requests;
}

/** Approves a request as a per-pool override for the requester's pool only. quota overrides the requested number when given. */
export function approveQuotaRequest(id: number, quota?: number, comment?: string): Promise<QuotaRequest> {
	return post<QuotaRequest>(`/api/v1/admin/quota-requests/${id}/approve`, { quota, comment });
}

/** Denies a request; no override is created and other pools are unchanged. */
export function denyQuotaRequest(id: number, comment?: string): Promise<QuotaRequest> {
	return post<QuotaRequest>(`/api/v1/admin/quota-requests/${id}/deny`, { comment });
}
