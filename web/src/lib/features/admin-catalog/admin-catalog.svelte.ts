import { get, post, put, del, ApiRequestError } from '#lib/shared/api/client.js';
import { sortTemplates, templateWarnings } from './template-view';
import {
	fetchClusterOptions,
	resolveInitialAdminCluster,
	saveAdminCluster,
	type ClusterOption
} from '#lib/shared/clusters.js';
import { setContext, getContext } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';
import { STALE_REFRESH_MS } from '#lib/shared/visibility-refresh.js';
import { m } from '#lib/paraglide/messages.js';

export interface AdminNode {
	name: string;
	status: string;
	cpuCores: number;
	cpuUsage: number;
	memoryTotal: number;
	memoryUsed: number;
	storageTotal: number;
	storageUsed: number;
	vmCount: number;
	enabled: boolean;
	/** True for a stored approval whose node Proxmox no longer reports - 
	 *  the row stays listed so the admin can remove it. */
	missing?: boolean;
}

export interface AdminStorage {
	name: string;
	node: string;
	type: string;
	totalBytes: number;
	usedBytes: number;
	enabled: boolean;
	/** One row per cluster for a datastore every node sees; node is empty. */
	shared?: boolean;
	nodeCount?: number;
	/** True for a synthetic row representing a node that has no storage. */
	noStorage?: boolean;
	/** True for a stored approval whose storage Proxmox no longer reports. */
	missing?: boolean;
}

export interface AdminBridge {
	name: string;
	node: string;
	active: boolean;
	comment: string;
	enabled: boolean;
	/** True for a stored approval whose bridge Proxmox no longer reports. */
	missing?: boolean;
}

export interface AdminISO {
	storage: string;
	node: string;
	file: string;
	sizeBytes: number;
	enabled: boolean;
	/** True for a stored approval whose ISO file Proxmox no longer reports. */
	missing?: boolean;
	/** One row per cluster for an ISO on shared storage; node is one node that sees it. */
	shared?: boolean;
	nodeCount?: number;
}

export interface AdminTemplate {
	vmid: number;
	node: string;
	name: string;
	diskStorage: string;
	diskSizeGB: number;
	diskBus: string;
	enabled: boolean;
	/** True for a stored approval whose template Proxmox no longer reports - 
	 *  the row stays listed so the admin can remove it. */
	missing: boolean;
	/** True when the template's config read failed (issue 03) - the row is
	 *  greyed out and enabling is refused (disabling stays possible). */
	diskUnreadable: boolean;
	/** True when an admin pinned the editable fields (schemaV26). The list
	 *  then shows the stored (overridden) values instead of the discovered
	 *  ones and the drift write-back is skipped. */
	overrideDiscovery: boolean;
	/** True when the disk's storage is an enabled catalog storage on the
	 *  template's node (the clone-time check). */
	diskStorageApproved: boolean;
	/** Pinned description when overrideDiscovery is set, else the Proxmox one. */
	description: string;
	osType: string;
	tags: string[];
	agent: boolean;
	cloudInitCapable: boolean;
	sockets: number;
	cores: number;
	memoryMB: number;
	diskCount: number;
	diskTotalGB: number;
	networkInterfaces: TemplateNetworkInterface[];
}

export interface TemplateNetworkInterface {
	index: number;
	bridge: string;
	model: string;
	mac: string;
	vlan: number | null;
	rateMbps: number | null;
	firewall: boolean;
	mtu: number;
	ipAddresses: string[];
}

/** The editable field set of a catalog_templates row, sent on PUT
 *  /api/v1/admin/templates/{cluster}/{vmid} (schemaV26 override). */
export interface AdminTemplatePatch {
	node: string;
	name: string;
	diskStorage: string;
	diskSizeGB: number;
	diskBus: string;
	description: string;
}

interface ToggleResponse {
	name: string;
	enabled: boolean;
}

interface StorageToggleResponse {
	name: string;
	node: string;
	enabled: boolean;
}

interface BridgeToggleResponse {
	name: string;
	node: string;
	enabled: boolean;
}

interface ISOToggleResponse {
	node: string;
	storage: string;
	file: string;
	enabled: boolean;
}

interface TemplateToggleResponse {
	vmid: number;
	enabled: boolean;
}

/**
 * AdminCatalogStore manages the discover-and-approve state for nodes,
 * storages, bridges, and ISOs. One store instance per admin page, via context
 * (constitution VII: no module singletons). API responses are $state.raw - 
 * they are API data, not form edits.
 */
export class AdminCatalogStore {
	clusterOptions = $state.raw<ClusterOption[]>([]);
	cluster = $state('');
	nodes = $state.raw<AdminNode[]>([]);
	storages = $state.raw<AdminStorage[]>([]);
	bridges = $state.raw<AdminBridge[]>([]);
	isos = $state.raw<AdminISO[]>([]);
	templates = $state.raw<AdminTemplate[]>([]);

	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	/** Latest-wins guard for loadAll (see VmCreateStore for the pattern). */
	#loadRequestId = 0;
	#templateCluster = '';
	/** `Date.now()` of the last completed load - `refreshIfStale()` uses it to
	 * skip reloads fresher than the interval. */
	lastLoadedAt = 0;

	toggling = $state.raw<string | null>(null);
	toggleError = $state.raw<string | null>(null);

	isoSearch = $state('');
	isoStorageFilter = $state('');
	isoNodeFilter = $state('');
	isoEnabledFilter: 'all' | 'enabled' | 'disabled' = $state('all');
	isoSortBy: ISOSortColumn = $state('file');
	isoSortDir: 'asc' | 'desc' = $state('asc');


	storageSearch = $state('');
	storageNodeFilter = $state('');
	storageTypeFilter = $state('');
	storageEnabledFilter: 'all' | 'enabled' | 'disabled' = $state('all');
	storageSortBy: StorageSortColumn = $state('name');
	storageSortDir: 'asc' | 'desc' = $state('asc');

	bridgeSearch = $state('');
	bridgeNodeFilter = $state('');
	bridgeActiveFilter: 'all' | 'active' | 'inactive' = $state('all');
	bridgeEnabledFilter: 'all' | 'enabled' | 'disabled' = $state('all');
	bridgeSortBy: BridgeSortColumn = $state('name');
	bridgeSortDir: 'asc' | 'desc' = $state('asc');

	nodeSearch = $state('');
	nodeStatusFilter = $state('');
	nodeEnabledFilter: 'all' | 'enabled' | 'disabled' = $state('all');
	nodeSortBy: NodeSortColumn = $state('name');
	nodeSortDir: 'asc' | 'desc' = $state('asc');

	templateSearch = $state('');
	templateStorageFilter = $state('');
	templateNodeFilter = $state('');
	templateEnabledFilter: 'all' | 'enabled' | 'disabled' = $state('all');
	templateWarningFilter: 'all' | 'warning' | 'clean' = $state('all');
	templateSortBy: TemplateSortColumn = $state('vmid');
	templateSortDir: 'asc' | 'desc' = $state('asc');

	// Items on a disabled node stay stored (re-enabling restores them) but are hidden from admin pages.
	disabledNodeNames = $derived(new SvelteSet(this.nodes.filter((n) => !n.enabled).map((n) => n.name)));
	#onEnabledNode = (node: string): boolean => !this.disabledNodeNames.has(node);

	filteredIsos = $derived(
		sortIsos(
			this.isos.filter((iso) => {
				if (!iso.shared && !this.#onEnabledNode(iso.node)) return false;
				const search = this.isoSearch.toLowerCase();
				if (search && !iso.file.toLowerCase().includes(search)) return false;
				if (this.isoStorageFilter && iso.storage !== this.isoStorageFilter) return false;
				if (this.isoNodeFilter && !iso.shared && iso.node !== this.isoNodeFilter) return false;
				if (this.isoEnabledFilter === 'enabled' && !iso.enabled) return false;
				if (this.isoEnabledFilter === 'disabled' && iso.enabled) return false;
				return true;
			}),
			this.isoSortBy,
			this.isoSortDir
		)
	);

	isoStorageOptions = $derived([...new SvelteSet(this.isos.map((i) => i.storage))].sort());
	isoNodeOptions = $derived([...new SvelteSet(this.isos.filter((x) => !x.shared && this.#onEnabledNode(x.node)).map((i) => i.node))].sort());


	filteredRealStorages = $derived.by(() => {
		const search = this.storageSearch.toLowerCase();
		return this.storages.filter((storage) => {
			if (!this.#onEnabledNode(storage.node)) return false;
			if (search) {
				const match =
					storage.name.toLowerCase().includes(search) ||
					storage.node.toLowerCase().includes(search) ||
					storage.type.toLowerCase().includes(search);
				if (!match) return false;
			}
			if (this.storageNodeFilter && !storage.shared && storage.node !== this.storageNodeFilter) return false;
			if (this.storageTypeFilter && storage.type !== this.storageTypeFilter) return false;
			if (this.storageEnabledFilter === 'enabled' && !storage.enabled) return false;
			if (this.storageEnabledFilter === 'disabled' && storage.enabled) return false;
			return true;
		});
	});

	filteredStorages = $derived.by(() => {
		const search = this.storageSearch.toLowerCase();
		// A shared storage is available on every node, so no node lacks storage.
		const hasShared = this.storages.some((s) => s.shared);
		const storageNodes = new SvelteSet(this.storages.map((s) => s.node));
		let selectedNodeNames: string[];
		if (this.storageNodeFilter) {
			selectedNodeNames = this.nodes.some((n) => n.name === this.storageNodeFilter) ? [this.storageNodeFilter] : [];
		} else if (search) {
			selectedNodeNames = this.nodes.filter((n) => n.name.toLowerCase().includes(search)).map((n) => n.name);
		} else {
			selectedNodeNames = this.nodes.map((n) => n.name);
		}
		selectedNodeNames = selectedNodeNames.filter(this.#onEnabledNode);

		const placeholders: AdminStorage[] = selectedNodeNames
			.filter((node) => !hasShared && !storageNodes.has(node))
			.map((node) => ({
				name: '',
				node,
				type: '',
				totalBytes: 0,
				usedBytes: 0,
				enabled: false,
				noStorage: true
			}));

		return sortStorages([...this.filteredRealStorages, ...placeholders], this.storageSortBy, this.storageSortDir);
	});

	filteredStorageCount = $derived(this.filteredRealStorages.length);

	storageNodeOptions = $derived([...new SvelteSet(this.nodes.filter((n) => n.enabled).map((n) => n.name))].sort());
	storageTypeOptions = $derived([...new SvelteSet(this.storages.map((s) => s.type))].sort());

	filteredBridges = $derived(
		sortBridges(
			this.bridges.filter((bridge) => {
				if (!this.#onEnabledNode(bridge.node)) return false;
				const search = this.bridgeSearch.toLowerCase();
				if (search) {
					const match =
						bridge.name.toLowerCase().includes(search) ||
						bridge.node.toLowerCase().includes(search) ||
						(bridge.comment || '').toLowerCase().includes(search);
					if (!match) return false;
				}
				if (this.bridgeNodeFilter && bridge.node !== this.bridgeNodeFilter) return false;
				if (this.bridgeActiveFilter === 'active' && !bridge.active) return false;
				if (this.bridgeActiveFilter === 'inactive' && bridge.active) return false;
				if (this.bridgeEnabledFilter === 'enabled' && !bridge.enabled) return false;
				if (this.bridgeEnabledFilter === 'disabled' && bridge.enabled) return false;
				return true;
			}),
			this.bridgeSortBy,
			this.bridgeSortDir
		)
	);

	bridgeNodeOptions = $derived([...new SvelteSet(this.bridges.filter((x) => this.#onEnabledNode(x.node)).map((b) => b.node))].sort());

	filteredNodes = $derived(
		sortNodes(
			this.nodes.filter((node) => {
				if (this.nodeSearch && !node.name.toLowerCase().includes(this.nodeSearch.toLowerCase())) return false;
				if (this.nodeStatusFilter && node.status !== this.nodeStatusFilter) return false;
				if (this.nodeEnabledFilter === 'enabled' && !node.enabled) return false;
				if (this.nodeEnabledFilter === 'disabled' && node.enabled) return false;
				return true;
			}),
			this.nodeSortBy,
			this.nodeSortDir
		)
	);

	nodeStatusFilterOptions = $derived([...new SvelteSet(this.nodes.map((n) => n.status))].sort());

	filteredTemplates = $derived(
		sortTemplates(
			this.templates.filter((tmpl) => {
				if (!this.#onEnabledNode(tmpl.node)) return false;
				const search = this.templateSearch.toLowerCase();
				if (search && !tmpl.name.toLowerCase().includes(search) && String(tmpl.vmid) !== search) return false;
				if (this.templateStorageFilter && tmpl.diskStorage !== this.templateStorageFilter) return false;
				if (this.templateNodeFilter && tmpl.node !== this.templateNodeFilter) return false;
				if (this.templateEnabledFilter === 'enabled' && !tmpl.enabled) return false;
				if (this.templateEnabledFilter === 'disabled' && tmpl.enabled) return false;
				const warned = templateWarnings(tmpl).length > 0;
				if (this.templateWarningFilter === 'warning' && !warned) return false;
				if (this.templateWarningFilter === 'clean' && warned) return false;
				return true;
			}),
			this.templateSortBy,
			this.templateSortDir
		)
	);

	templateStorageOptions = $derived(
		[...new SvelteSet(this.templates.map((t) => t.diskStorage).filter((storage) => storage !== ''))].sort()
	);
	templateNodeOptions = $derived([...new SvelteSet(this.templates.filter((x) => this.#onEnabledNode(x.node)).map((t) => t.node))].sort());

	setStorageSort(column: StorageSortColumn): void {
		if (this.storageSortBy === column) {
			this.storageSortDir = this.storageSortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.storageSortBy = column;
			this.storageSortDir = 'asc';
		}
	}

	setBridgeSort(column: BridgeSortColumn): void {
		if (this.bridgeSortBy === column) {
			this.bridgeSortDir = this.bridgeSortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.bridgeSortBy = column;
			this.bridgeSortDir = 'asc';
		}
	}

	setISOSort(column: ISOSortColumn): void {
		if (this.isoSortBy === column) {
			this.isoSortDir = this.isoSortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.isoSortBy = column;
			this.isoSortDir = 'asc';
		}
	}

	setNodeSort(column: NodeSortColumn): void {
		if (this.nodeSortBy === column) {
			this.nodeSortDir = this.nodeSortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.nodeSortBy = column;
			this.nodeSortDir = 'asc';
		}
	}

	resetISOFilters(): void {
		this.isoSearch = '';
		this.isoStorageFilter = '';
		this.isoNodeFilter = '';
		this.isoEnabledFilter = 'all';
		this.isoSortBy = 'file';
		this.isoSortDir = 'asc';
	}

	resetStorageFilters(): void {
		this.storageSearch = '';
		this.storageNodeFilter = '';
		this.storageTypeFilter = '';
		this.storageEnabledFilter = 'all';
		this.storageSortBy = 'name';
		this.storageSortDir = 'asc';
	}

	resetBridgeFilters(): void {
		this.bridgeSearch = '';
		this.bridgeNodeFilter = '';
		this.bridgeActiveFilter = 'all';
		this.bridgeEnabledFilter = 'all';
		this.bridgeSortBy = 'name';
		this.bridgeSortDir = 'asc';
	}

	resetNodeFilters(): void {
		this.nodeSearch = '';
		this.nodeStatusFilter = '';
		this.nodeEnabledFilter = 'all';
		this.nodeSortBy = 'name';
		this.nodeSortDir = 'asc';
	}

	setTemplateSort(column: TemplateSortColumn): void {
		if (this.templateSortBy === column) {
			this.templateSortDir = this.templateSortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.templateSortBy = column;
			this.templateSortDir = 'asc';
		}
	}

	resetTemplateFilters(): void {
		this.templateSearch = '';
		this.templateStorageFilter = '';
		this.templateNodeFilter = '';
		this.templateEnabledFilter = 'all';
		this.templateWarningFilter = 'all';
		this.templateSortBy = 'vmid';
		this.templateSortDir = 'asc';
	}

	async loadClusters(): Promise<void> {
		const requestId = this.#loadRequestId;
		try {
			const options = await fetchClusterOptions();
			if (requestId !== this.#loadRequestId) return;
			this.clusterOptions = options;
			if (this.clusterOptions.length > 0) {
				this.cluster = resolveInitialAdminCluster(this.clusterOptions, this.cluster);
			}
		} catch (error: unknown) {
			if (requestId !== this.#loadRequestId) return;
			this.error = error instanceof ApiRequestError ? error.message : m['admin.catalog.loadClustersError']();
		}
	}

	async loadAll(): Promise<void> {
		const requestId = ++this.#loadRequestId;
		await this.loadClusters();
		if (requestId !== this.#loadRequestId) return;
		this.loading = true;
		this.error = null;
		try {
			const [nodes, storages, bridges, isos] = await Promise.all([
				get<AdminNode[]>(`/api/v1/admin/nodes?cluster=${encodeURIComponent(this.cluster)}`),
				get<AdminStorage[]>(`/api/v1/admin/storages?cluster=${encodeURIComponent(this.cluster)}`),
				get<AdminBridge[]>(`/api/v1/admin/bridges?cluster=${encodeURIComponent(this.cluster)}`),
				get<AdminISO[]>(`/api/v1/admin/isos?cluster=${encodeURIComponent(this.cluster)}`)
			]);
			if (requestId !== this.#loadRequestId) return;
			this.nodes = nodes;
			this.storages = storages;
			this.bridges = bridges;
			this.isos = isos;
			this.lastLoadedAt = Date.now();
		} catch (err) {
			if (requestId === this.#loadRequestId) {
				this.error = err instanceof ApiRequestError ? err.message : m['admin.catalog.loadError']();
			}
		} finally {
			if (requestId === this.#loadRequestId) this.loading = false;
		}
	}

	/** Reloads when the last completed load is older than `minIntervalMs` -
	 * the visibility/poll hook calls this instead of loading on every tick.
	 * The loader defaults to `loadAll`; the templates page passes its own
	 * since templates are a separate, slower fetch. */
	async refreshIfStale(
		loader: () => Promise<void> = () => this.loadAll(),
		minIntervalMs: number = STALE_REFRESH_MS
	): Promise<void> {
		if (Date.now() - this.lastLoadedAt <= minIntervalMs) return;
		await loader();
	}

	setCluster(value: string): void {
		saveAdminCluster(value);
		this.cluster = value;
		this.nodes = [];
		this.storages = [];
		this.bridges = [];
		this.isos = [];
		void this.loadAll();
	}

	/** Loads templates and their node availability together. Template discovery
	 *  is N+1 against Proxmox, so it must never ride on loadAll() - the nodes/
	 *  storages/bridges/ISOs pages must not pay for it. */
	async loadTemplates(): Promise<void> {
		const requestId = ++this.#loadRequestId;
		if (this.cluster !== this.#templateCluster) this.templates = [];
		await this.loadClusters();
		if (requestId !== this.#loadRequestId) return;
		if (this.cluster !== this.#templateCluster) this.templates = [];
		this.loading = true;
		this.error = null;
		try {
			const cluster = encodeURIComponent(this.cluster);
			const [nodes, templates] = await Promise.all([
				get<AdminNode[]>(`/api/v1/admin/nodes?cluster=${cluster}`),
				get<AdminTemplate[]>(`/api/v1/admin/templates?cluster=${cluster}`)
			]);
			if (requestId !== this.#loadRequestId) return;
			this.nodes = nodes;
			this.templates = templates;
			this.#templateCluster = this.cluster;
			this.lastLoadedAt = Date.now();
		} catch (err) {
			if (requestId !== this.#loadRequestId) return;
			this.error = err instanceof ApiRequestError ? err.message : m['admin.catalog.loadError']();
		} finally {
			if (requestId === this.#loadRequestId) this.loading = false;
		}
	}

	// #mutate holds the one mutation skeleton every toggle/remove shares:
	// toggling key set, error reset, run, apply, translate-or-rethrow.
	async #mutate(opts: {
		key: string;
		fallbackMsg: string;
		run: () => Promise<unknown>;
		apply: () => void;
	}): Promise<void> {
		this.toggling = opts.key;
		this.toggleError = null;
		try {
			await opts.run();
			opts.apply();
		} catch (err) {
			this.toggleError = err instanceof ApiRequestError ? err.message : opts.fallbackMsg;
			throw err;
		} finally {
			this.toggling = null;
		}
	}

	async toggleNode(name: string, enabled: boolean): Promise<void> {
		await this.#mutate({
			key: `node:${name}`,
			fallbackMsg: m['admin.catalog.toggleNodeError'](),
			run: () => post<ToggleResponse>('/api/v1/admin/nodes/toggle', { cluster: this.cluster, name, enabled }),
			apply: () => {
				this.nodes = this.nodes.map((n) => (n.name === name ? { ...n, enabled } : n));
			}
		});
	}

	async toggleStorage(name: string, node: string, enabled: boolean): Promise<void> {
		await this.#mutate({
			key: `storage:${name}@${node}`,
			fallbackMsg: m['admin.catalog.toggleStorageError'](),
			run: () =>
				post<StorageToggleResponse>('/api/v1/admin/storages/toggle', {
					cluster: this.cluster,
					name,
					node,
					enabled
				}),
			apply: () => {
				this.storages = this.storages.map((s) =>
					s.name === name && s.node === node ? { ...s, enabled } : s
				);
			}
		});
	}

	async toggleBridge(node: string, name: string, enabled: boolean): Promise<void> {
		await this.#mutate({
			key: `bridge:${node}/${name}`,
			fallbackMsg: m['admin.catalog.toggleBridgeError'](),
			run: () =>
				post<BridgeToggleResponse>('/api/v1/admin/bridges/toggle', {
					cluster: this.cluster,
					node,
					name,
					enabled
				}),
			apply: () => {
				this.bridges = this.bridges.map((bridge) =>
					bridge.node === node && bridge.name === name ? { ...bridge, enabled } : bridge
				);
			}
		});
	}

	async toggleISO(node: string, storage: string, file: string, enabled: boolean): Promise<void> {
		await this.#mutate({
			key: `iso:${node}:${storage}:${file}`,
			fallbackMsg: m['admin.catalog.toggleIsoError'](),
			run: () =>
				post<ISOToggleResponse>('/api/v1/admin/isos/toggle', {
					cluster: this.cluster,
					node,
					storage,
					file,
					enabled
				}),
			apply: () => {
				this.isos = this.isos.map((i) =>
					i.node === node && i.storage === storage && i.file === file ? { ...i, enabled } : i
				);
			}
		});
	}

	/** Removes an orphan node approval - offered by the UI on missing rows only. */
	async removeNode(name: string): Promise<void> {
		await this.#mutate({
			key: `node:${name}`,
			fallbackMsg: m['admin.catalog.removeNodeError'](),
			run: () => del(`/api/v1/admin/nodes/${encodeURIComponent(this.cluster)}/${encodeURIComponent(name)}`),
			apply: () => {
				this.nodes = this.nodes.filter((n) => n.name !== name);
			}
		});
	}

	/** Removes an orphan storage approval - offered by the UI on missing rows only. */
	async removeStorage(name: string, node: string): Promise<void> {
		await this.#mutate({
			key: `storage:${name}@${node}`,
			fallbackMsg: m['admin.catalog.removeStorageError'](),
			run: () =>
				del(`/api/v1/admin/storages/${encodeURIComponent(this.cluster)}/${encodeURIComponent(node)}/${encodeURIComponent(name)}`),
			apply: () => {
				this.storages = this.storages.filter((s) => !(s.name === name && s.node === node));
			}
		});
	}

	/** Removes an orphan bridge approval - offered by the UI on missing rows only. */
	async removeBridge(node: string, name: string): Promise<void> {
		await this.#mutate({
			key: `bridge:${node}/${name}`,
			fallbackMsg: m['admin.catalog.removeBridgeError'](),
			run: () =>
				del(`/api/v1/admin/bridges/${encodeURIComponent(this.cluster)}/${encodeURIComponent(node)}/${encodeURIComponent(name)}`),
			apply: () => {
				this.bridges = this.bridges.filter((b) => !(b.node === node && b.name === name));
			}
		});
	}

	/** Removes an orphan ISO approval - offered by the UI on missing rows only. */
	async removeISO(node: string, storage: string, file: string): Promise<void> {
		await this.#mutate({
			key: `iso:${node}:${storage}:${file}`,
			fallbackMsg: m['admin.catalog.removeIsoError'](),
			run: () =>
				del(`/api/v1/admin/isos/${encodeURIComponent(this.cluster)}/${encodeURIComponent(node)}/${encodeURIComponent(storage)}/${encodeURIComponent(file)}`),
			apply: () => {
				this.isos = this.isos.filter((i) => !(i.node === node && i.storage === storage && i.file === file));
			}
		});
	}


	async toggleTemplate(vmid: number, enabled: boolean): Promise<void> {
		this.toggling = `template:${vmid}`;
		this.toggleError = null;
		// Optimistic flip (T02): update the row immediately, roll back on
		// failure.
		this.templates = this.templates.map((t) => (t.vmid === vmid ? { ...t, enabled } : t));
		try {
			await post<TemplateToggleResponse>('/api/v1/admin/templates/toggle', {
				cluster: this.cluster,
				vmid,
				enabled
			});
		} catch (err) {
			this.templates = this.templates.map((t) => (t.vmid === vmid ? { ...t, enabled: !enabled } : t));
			this.toggleError = err instanceof ApiRequestError ? err.message : m['admin.catalog.toggleTemplateError']();
			throw err;
		} finally {
			this.toggling = null;
		}
	}

	/** Removes an approval row (issue 02) - offered by the UI on missing
	 *  (orphaned) rows only; the API deletes any approval. */
	async removeTemplate(vmid: number): Promise<void> {
		await this.#mutate({
			key: `template:${vmid}`,
			fallbackMsg: m['admin.templates.removeError'](),
			run: () => del(`/api/v1/admin/templates/${encodeURIComponent(this.cluster)}/${vmid}`),
			apply: () => {
				this.templates = this.templates.filter((t) => t.vmid !== vmid);
			}
		});
	}

	/** Overrides a template's editable fields and pins the row against
	 *  discovery-wins write-back (schemaV26). The cluster comes from the
	 *  store's current cluster selection. */
	async updateTemplate(vmid: number, patch: AdminTemplatePatch): Promise<void> {
		this.toggling = `template:${vmid}`;
		this.toggleError = null;
		try {
			const updated = await put<AdminTemplate>(
				`/api/v1/admin/templates/${encodeURIComponent(this.cluster)}/${vmid}`,
				patch
			);
			// Preserve enabled/missing/diskUnreadable from the existing row;
			// the PUT response only carries the overridden field values.
			this.templates = this.templates.map((t) =>
				t.vmid === vmid
					? { ...t, ...patch, overrideDiscovery: true, enabled: updated.enabled || t.enabled }
					: t
			);
		} catch (err) {
			this.toggleError = err instanceof ApiRequestError ? err.message : m['admin.templates.updateError']();
			throw err;
		} finally {
			this.toggling = null;
		}
	}
}

export type ISOSortColumn = 'file' | 'storage' | 'node' | 'size' | 'enabled';
export type StorageSortColumn = 'name' | 'node' | 'type' | 'usage' | 'enabled';
export type BridgeSortColumn = 'name' | 'node' | 'active' | 'comment' | 'enabled';
export type NodeSortColumn = 'name' | 'status' | 'vmCount' | 'cpuUsage' | 'memoryUsage' | 'enabled';
export type TemplateSortColumn = 'vmid' | 'name' | 'node' | 'cpu' | 'memory' | 'disk' | 'enabled';

function sortBridges(bridges: AdminBridge[], sortBy: BridgeSortColumn, dir: 'asc' | 'desc'): AdminBridge[] {
	const sorted = [...bridges].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'name':
				cmp = a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			case 'node':
				cmp = a.node.localeCompare(b.node) || a.name.localeCompare(b.name);
				break;
			case 'active':
				cmp = Number(a.active) - Number(b.active) || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			case 'comment':
				cmp = (a.comment || '').localeCompare(b.comment || '') || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			case 'enabled':
				cmp = Number(a.enabled) - Number(b.enabled) || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}

function sortStorages(storages: AdminStorage[], sortBy: StorageSortColumn, dir: 'asc' | 'desc'): AdminStorage[] {
	const sorted = [...storages].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'name':
				cmp = a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			case 'node':
				cmp = a.node.localeCompare(b.node) || a.name.localeCompare(b.name);
				break;
			case 'type':
				cmp = a.type.localeCompare(b.type) || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			case 'usage': {
				const aPct = a.totalBytes > 0 ? a.usedBytes / a.totalBytes : 0;
				const bPct = b.totalBytes > 0 ? b.usedBytes / b.totalBytes : 0;
				cmp = aPct - bPct || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
			}
			case 'enabled':
				cmp = Number(a.enabled) - Number(b.enabled) || a.name.localeCompare(b.name) || a.node.localeCompare(b.node);
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}

function sortIsos(isos: AdminISO[], sortBy: ISOSortColumn, dir: 'asc' | 'desc'): AdminISO[] {
	const sorted = [...isos].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'file':
				cmp = a.file.localeCompare(b.file);
				break;
			case 'storage':
				cmp = a.storage.localeCompare(b.storage) || a.file.localeCompare(b.file);
				break;
			case 'node':
				cmp = a.node.localeCompare(b.node) || a.file.localeCompare(b.file);
				break;
			case 'size':
				cmp = a.sizeBytes - b.sizeBytes || a.file.localeCompare(b.file);
				break;
			case 'enabled':
				cmp = Number(a.enabled) - Number(b.enabled) || a.file.localeCompare(b.file);
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}

function sortNodes(nodes: AdminNode[], sortBy: NodeSortColumn, dir: 'asc' | 'desc'): AdminNode[] {
	const sorted = [...nodes].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'name':
				cmp = a.name.localeCompare(b.name);
				break;
			case 'status':
				cmp = a.status.localeCompare(b.status) || a.name.localeCompare(b.name);
				break;
			case 'vmCount':
				cmp = a.vmCount - b.vmCount || a.name.localeCompare(b.name);
				break;
			case 'cpuUsage':
				cmp = a.cpuUsage - b.cpuUsage || a.name.localeCompare(b.name);
				break;
			case 'memoryUsage': {
				const aPct = a.memoryTotal > 0 ? a.memoryUsed / a.memoryTotal : 0;
				const bPct = b.memoryTotal > 0 ? b.memoryUsed / b.memoryTotal : 0;
				cmp = aPct - bPct || a.name.localeCompare(b.name);
				break;
			}
			case 'enabled':
				cmp = Number(a.enabled) - Number(b.enabled) || a.name.localeCompare(b.name);
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}

const ADMIN_CATALOG_CONTEXT_KEY = Symbol('admin-catalog');

export function setAdminCatalogContext(): AdminCatalogStore {
	const store = new AdminCatalogStore();
	setContext(ADMIN_CATALOG_CONTEXT_KEY, store);
	return store;
}

export function getAdminCatalogContext(): AdminCatalogStore {
	return getContext<AdminCatalogStore>(ADMIN_CATALOG_CONTEXT_KEY);
}
