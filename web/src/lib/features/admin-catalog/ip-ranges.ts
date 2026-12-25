import { del, get, put } from '#lib/shared/api/client.js';

/** Addresses PVMSS may give to new VMs on one network (vlan 0 = untagged). */
export interface IpRange {
	bridge: string;
	vlan: number;
	firstIp: string;
	lastIp: string;
	prefix: number;
	gateway: string;
	dns: string;
	total: number;
	used: number;
}

export type IpRangeInput = Omit<IpRange, 'total' | 'used'>;

export function fetchIpRanges(cluster: string): Promise<IpRange[]> {
	return get<IpRange[]>(`/api/v1/admin/ip-ranges?cluster=${encodeURIComponent(cluster)}`);
}

/** Creates or replaces the range of one network. */
export function saveIpRange(cluster: string, { bridge, vlan, ...body }: IpRangeInput): Promise<IpRange> {
	return put<IpRange>(rangePath(cluster, bridge, vlan), body);
}

export function removeIpRange(cluster: string, bridge: string, vlan: number): Promise<void> {
	return del<void>(rangePath(cluster, bridge, vlan));
}

function rangePath(cluster: string, bridge: string, vlan: number): string {
	return `/api/v1/admin/ip-ranges/${encodeURIComponent(cluster)}/${encodeURIComponent(bridge)}/${vlan}`;
}
