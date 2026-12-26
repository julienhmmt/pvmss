import {
	fetchCloudImageOptions,
	fetchTemplateBuilds,
	isRunning,
	type CloudImage,
	type CloudImageOptions,
	type TemplateBuild
} from './template-builds';
import { AdminClusterStore } from '#lib/shared/admin-cluster.svelte.js';
import { m } from '#lib/paraglide/messages.js';

const POLL_MS = 3000;

function distinct(values: string[]): string[] {
	return [...new Set(values)].sort((a, b) => a.localeCompare(b));
}

function compare(a: CloudImage, b: CloudImage, column: CloudImageColumn): number {
	if (column === 'size') return a.sizeBytes - b.sizeBytes;
	if (column === 'node') return a.nodes.join().localeCompare(b.nodes.join());
	return a[column].localeCompare(b[column]);
}

export type CloudImageColumn = 'file' | 'storage' | 'node' | 'size';

/** Cloud images of a cluster, and the templates being built from them. */
export class CloudImagesStore extends AdminClusterStore {
	cluster = $state('');
	options = $state.raw<CloudImageOptions | null>(null);
	builds = $state.raw<TemplateBuild[]>([]);
	search = $state('');
	storageFilter = $state('');
	nodeFilter = $state('');
	sortBy: CloudImageColumn = $state('file');
	sortDir: 'asc' | 'desc' = $state('asc');

	readonly storageNames = $derived(distinct((this.options?.images ?? []).map((image) => image.storage)));
	readonly nodeNames = $derived(distinct((this.options?.images ?? []).flatMap((image) => image.nodes)));
	readonly filtered = $derived.by(() => {
		const wanted = this.search.trim().toLowerCase();
		const images = (this.options?.images ?? []).filter(
			(image) =>
				image.file.toLowerCase().includes(wanted) &&
				(this.storageFilter === '' || image.storage === this.storageFilter) &&
				(this.nodeFilter === '' || image.nodes.includes(this.nodeFilter))
		);
		const direction = this.sortDir === 'asc' ? 1 : -1;
		return images.sort((a, b) => direction * compare(a, b, this.sortBy) || a.file.localeCompare(b.file));
	});
	readonly filtering = $derived(this.search !== '' || this.storageFilter !== '' || this.nodeFilter !== '');
	readonly offlineNodes = $derived((this.options?.nodes ?? []).filter((node) => !node.online).map((node) => node.name));
	readonly running = $derived(this.builds.some(isRunning));

	override setCluster(value: string): void {
		this.resetFilters();
		super.setCluster(value);
	}

	resetFilters(): void {
		this.search = '';
		this.storageFilter = '';
		this.nodeFilter = '';
	}

	sort(column: CloudImageColumn): void {
		this.sortDir = this.sortBy === column && this.sortDir === 'asc' ? 'desc' : 'asc';
		this.sortBy = column;
	}

	async load(): Promise<void> {
		this.options = null;
		this.builds = [];
		await this.loadForCluster(
			m['admin.cloudImages.errorLoad'],
			async () => Promise.all([fetchCloudImageOptions(this.cluster), fetchTemplateBuilds(this.cluster)]),
			([options, builds]) => {
				this.options = options;
				this.builds = builds;
			}
		);
	}

	/** Follows a running build. Returns the way to stop, for an effect. */
	follow(): (() => void) | undefined {
		if (!this.running) return undefined;
		const timer = setInterval(() => void this.refreshBuilds(), POLL_MS);
		return () => clearInterval(timer);
	}

	/** Reads the progress again. An image just downloaded joins the list once its build ends. */
	async refreshBuilds(): Promise<void> {
		const cluster = this.cluster;
		try {
			const builds = await fetchTemplateBuilds(cluster);
			if (cluster !== this.cluster) return;
			const ended = this.running && !builds.some(isRunning);
			this.builds = builds;
			if (!ended) return;
			const options = await fetchCloudImageOptions(cluster);
			if (cluster === this.cluster) this.options = options;
		} catch {
			// The next poll retries.
		}
	}
}
