/**
 * Pure view logic for the admin VM templates table: the health warnings a
 * row can carry, the CPU and memory figures, and the sort. Kept out of the
 * store and the components so it is unit-testable on its own.
 */
import { formatGB, formatMB } from '#lib/shared/format-bytes.js';
import type { AdminTemplate, TemplateSortColumn } from './admin-catalog.svelte';

/** Number of table columns: VMID, Name, Node, CPU, Memory, Disk, status, actions. */
export const TEMPLATE_TABLE_COLUMNS = 8;

const MB_PER_GB = 1024;

/** Longest description Proxmox accepts; mirrors the server limit. */
export const TEMPLATE_DESCRIPTION_MAX = 8192;

/**
 * Characters that fit the row's clipped description (text-xs in a max-w-xs
 * cell). Approximate: the CSS does the real clipping, this only decides
 * whether the details panel repeats the full text.
 */
const ROW_DESCRIPTION_CHARS = 50;

/** True when the row clips this description, so the details must show it whole. */
export function isDescriptionClipped(description: string): boolean {
	return description.trim().length > ROW_DESCRIPTION_CHARS;
}

export type TemplateWarning = 'storage' | 'description' | 'agent';

/**
 * Health warnings for one row. A missing or unreadable template has no
 * trustworthy config to judge, so it carries none.
 */
export function templateWarnings(tmpl: AdminTemplate): TemplateWarning[] {
	if (tmpl.missing || tmpl.diskUnreadable) return [];

	const warnings: TemplateWarning[] = [];
	if (!tmpl.diskStorageApproved) warnings.push('storage');
	if (tmpl.description.trim() === '') warnings.push('description');
	if (!tmpl.agent) warnings.push('agent');

	return warnings;
}

/** Total vCPUs: sockets times cores. */
export function templateVCPUs(tmpl: AdminTemplate): number {
	return tmpl.sockets * tmpl.cores;
}

/** Memory in GB when it is a whole or large-enough figure, else MB. */
export function formatMemory(memoryMB: number): string {
	if (memoryMB >= MB_PER_GB) return formatGB(memoryMB / MB_PER_GB);

	return formatMB(memoryMB);
}

export function sortTemplates(
	templates: AdminTemplate[],
	sortBy: TemplateSortColumn,
	dir: 'asc' | 'desc'
): AdminTemplate[] {
	const sorted = [...templates].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'vmid':
				cmp = a.vmid - b.vmid || a.name.localeCompare(b.name);
				break;
			case 'name':
				cmp = a.name.localeCompare(b.name) || a.vmid - b.vmid;
				break;
			case 'node':
				cmp = a.node.localeCompare(b.node) || a.vmid - b.vmid;
				break;
			case 'cpu':
				cmp = templateVCPUs(a) - templateVCPUs(b) || a.vmid - b.vmid;
				break;
			case 'memory':
				cmp = a.memoryMB - b.memoryMB || a.vmid - b.vmid;
				break;
			case 'disk':
				cmp = a.diskSizeGB - b.diskSizeGB || a.diskStorage.localeCompare(b.diskStorage) || a.vmid - b.vmid;
				break;
			case 'enabled':
				cmp = Number(a.enabled) - Number(b.enabled) || a.vmid - b.vmid;
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}
