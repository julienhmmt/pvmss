import type { AdminTemplate } from '#lib/features/admin-catalog/admin-catalog.svelte.js';

/**
 * A complete, healthy admin template row. Tests override only the fields
 * they exercise, so a new AdminTemplate field never breaks old fixtures.
 */
export function adminTemplateFixture(overrides: Partial<AdminTemplate> = {}): AdminTemplate {
	return {
		vmid: 9000,
		node: 'pve-node-02',
		name: 'debian-12-cloud',
		diskStorage: 'local-lvm',
		diskSizeGB: 8,
		diskBus: 'scsi',
		enabled: true,
		missing: false,
		diskUnreadable: false,
		overrideDiscovery: false,
		diskStorageApproved: true,
		description: 'Debian 12 cloud image',
		osType: 'l26',
		tags: ['golden'],
		agent: true,
		cloudInitCapable: true,
		sockets: 1,
		cores: 2,
		memoryMB: 2048,
		diskCount: 1,
		diskTotalGB: 8,
		networkInterfaces: [
			{
				index: 0,
				bridge: 'vmbr0',
				model: 'virtio',
				mac: 'AA:BB:CC:DD:EE:FF',
				vlan: null,
				rateMbps: null,
				firewall: false,
				mtu: 0,
				ipAddresses: []
			}
		],
		...overrides
	};
}
