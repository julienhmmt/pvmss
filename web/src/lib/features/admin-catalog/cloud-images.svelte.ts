import {
	fetchCloudImageOptions,
	fetchTemplateBuilds,
	isRunning,
	type CloudImageOptions,
	type TemplateBuild
} from './template-builds';
import { AdminClusterStore } from '#lib/shared/admin-cluster.svelte.js';
import { m } from '#lib/paraglide/messages.js';

/** Cloud images of a cluster, and the templates being built from them. */
export class CloudImagesStore extends AdminClusterStore {
	cluster = $state('');
	options = $state.raw<CloudImageOptions | null>(null);
	builds = $state.raw<TemplateBuild[]>([]);
	readonly running = $derived(this.builds.some(isRunning));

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
