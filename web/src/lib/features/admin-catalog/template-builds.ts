import { get, post } from '#lib/shared/api/client.js';

export interface NodeResource {
	node: string;
	name: string;
}

export interface CloudImage {
	node: string;
	storage: string;
	file: string;
	sizeBytes: number;
}

/** What a template can be built from and on. Disk storages and bridges are the approved ones. */
export interface CloudImageOptions {
	images: CloudImage[];
	importStorages: NodeResource[];
	diskStorages: NodeResource[];
	bridges: NodeResource[];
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
