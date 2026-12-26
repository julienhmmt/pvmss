import { get, post } from '#lib/shared/api/client.js';

/** An image file. On a shared storage, every node in `nodes` sees the same one. */
export interface CloudImage {
	storage: string;
	shared: boolean;
	nodes: string[];
	file: string;
	sizeBytes: number;
}

export interface ImportStorage {
	name: string;
	shared: boolean;
	nodes: string[];
}

/** A node and its approved resources. */
export interface ImageNode {
	name: string;
	online: boolean;
	approved: boolean;
	diskStorages: string[];
	bridges: { name: string; comment: string }[];
}

/** What a template can be built from and on. */
export interface CloudImageOptions {
	images: CloudImage[];
	importStorages: ImportStorage[];
	nodes: ImageNode[];
}

export type BuildStep = 'download' | 'import' | 'convert' | 'done' | 'failed';

export interface TemplateBuild {
	id: number;
	node: string;
	name: string;
	image: string;
	/** 0 until the VM is created. */
	vmid: number;
	step: BuildStep;
	error: string;
	startedAt: string;
}

/** `file` for an image already on `imageStorage`, `url` to download it there first. */
export interface TemplateBuildInput {
	node: string;
	name: string;
	imageStorage: string;
	file: string;
	url: string;
	checksum: string;
	diskStorage: string;
	bridge: string;
	cpuCores: number;
	memoryMB: number;
	diskGB: number;
	uefi: boolean;
}

export function fetchCloudImageOptions(cluster: string): Promise<CloudImageOptions> {
	return get<CloudImageOptions>(`/api/v1/admin/cloud-images?cluster=${encodeURIComponent(cluster)}`);
}

export function fetchTemplateBuilds(cluster: string): Promise<TemplateBuild[]> {
	return get<TemplateBuild[]>(`/api/v1/admin/template-builds?cluster=${encodeURIComponent(cluster)}`);
}

export function startTemplateBuild(cluster: string, input: TemplateBuildInput): Promise<TemplateBuild> {
	return post<TemplateBuild>('/api/v1/admin/template-builds', { cluster, ...input });
}

export function isRunning(build: TemplateBuild): boolean {
	return build.step !== 'done' && build.step !== 'failed';
}

/** Whether users could create machines from a template on this node: they stay on it. */
export function canHostTemplate(node: ImageNode | undefined): boolean {
	return node !== undefined && node.online && node.approved && node.diskStorages.length > 0 && node.bridges.length > 0;
}

/** "local (pve1)", or "nfs (pve1, pve2)" for a shared storage. */
export function storageLocation(name: string, nodes: readonly string[]): string {
	return `${name} (${nodes.join(', ')})`;
}

/** A valid template name from an image file or address: debian-13-genericcloud-amd64. */
export function suggestTemplateName(source: string): string {
	const file = source.split(/[?#]/)[0]?.split('/').pop() ?? '';
	return file
		.replace(/\.(qcow2|img|raw|vmdk)$/i, '')
		.toLowerCase()
		.replace(/[^a-z0-9-]+/g, '-')
		.slice(0, 63)
		.replace(/^-+|-+$/g, '');
}
