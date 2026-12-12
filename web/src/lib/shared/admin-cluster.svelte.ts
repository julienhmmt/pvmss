import { ApiRequestError } from './api/client.js';
import { fetchClusterOptions, resolveInitialAdminCluster, saveAdminCluster, type ClusterOption } from './clusters.js';

/** Only the latest load may publish options, data, or errors for this store. */
export abstract class AdminClusterStore {
	abstract cluster: string;
	clusterOptions = $state.raw<ClusterOption[]>([]);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	errorCode = $state.raw<string | null>(null);
	#loadRequestId = 0;

	protected abstract load(): Promise<void>;

	setCluster(value: string): void {
		saveAdminCluster(value);
		this.cluster = value;
		void this.load();
	}

	protected async loadForCluster<T>(
		fallback: () => string,
		fetchData: (encodedCluster: string) => Promise<T>,
		apply: (data: T, isCurrent: () => boolean) => void | Promise<void>,
		{ reuseOptions = false, optionsError = fallback } = {}
	): Promise<void> {
		const requestId = ++this.#loadRequestId;
		const isCurrent = () => requestId === this.#loadRequestId;
		this.loading = true;
		this.error = null;
		this.errorCode = null;
		let message = optionsError;
		try {
			if (!reuseOptions || this.clusterOptions.length === 0) {
				const options = await fetchClusterOptions();
				if (!isCurrent()) return;
				this.clusterOptions = options;
				if (options.length) this.cluster = resolveInitialAdminCluster(options, this.cluster);
			}
			message = fallback;
			const data = await fetchData(encodeURIComponent(this.cluster));
			if (isCurrent()) await apply(data, isCurrent);
		} catch (error) {
			if (!isCurrent()) return;
			this.errorCode = error instanceof ApiRequestError ? error.code : null;
			this.error = error instanceof ApiRequestError ? error.message : message();
		} finally {
			if (isCurrent()) this.loading = false;
		}
	}
}
