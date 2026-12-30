import { formatGB, formatMB } from '#lib/shared/format-bytes.js';
import { normalizeVmName } from '#lib/features/vms/vm-name.js';
import { getContext, setContext } from 'svelte';
import { get, post, ApiRequestError } from '#lib/shared/api/client.js';
import { fetchClusterOptions, pinnedClusterOptions, type ClusterOption } from '#lib/shared/clusters.js';
import { m } from '#lib/paraglide/messages.js';
import { loginErrors, loginRequest, NO_LOGIN_ERRORS, type CloudInitRequest, type LoginErrors, type LoginFields } from './cloud-init-login';

export interface CatalogStorage {
	name: string;
	node: string;
	/** Absent when only Proxmox can tell. */
	snapshots?: boolean;
}

/** One approved bridge on one node - bridge approval is per-node, like
 *  storage, so a bridge option only makes sense scoped to the VM's node. */
export interface CatalogBridge {
	name: string;
	node: string;
	comment?: string;
}

export interface CatalogISO {
	storage: string;
	node: string;
	file: string;
}

export interface CatalogProfile {
	id: string;
	label: string;
	sockets: number;
	cpuCores: number;
	memoryMB: number;
	diskGB: number;
	bus: string;
	/** Admin-authored limited Markdown source, optional so test fixtures stay terse. Never rendered directly. */
	description?: string;
	/** Server-rendered, escaped HTML of `description`. The only field inserted via {@html}. */
	descriptionHtml?: string;
}

/** One approved Proxmox template (US2/issue-02). The VMID is the Proxmox
 *  VMID of the template VM; the node determines where the clone lands
 *  (D2b: cross-node clone is forbidden). DiskSizeGB is the template's
 *  disk size (reductions are rejected). DiskStorage is where the template's
 *  disk lives - the clone *source* storage, used to warn when the target
 *  storage differs (full copy instead of linked clone). */
export interface CatalogTemplate {
	vmid: number;
	node: string;
	name: string;
	diskSizeGB: number;
	diskStorage: string;
	/** Boot disk bus inherited by every clone (Proxmox clone cannot move it). */
	diskBus: string;
	/** Total disks the clone inherits, boot disk included. */
	diskCount: number;
	/** The clone accepts a login (user, password, SSH keys) on first boot. */
	cloudInitCapable?: boolean;
	/** The clone gets an address from the administrator's range. */
	fixedAddress?: boolean;
}

export interface CatalogTag {
	name: string;
	color: string;
}

/** The administrator-editable per-VM size ceiling (gabarit) - the same
 *  bounds the server re-checks on submit. */
export interface CatalogGabarit {
	maxSockets: number;
	maxCores: number;
	maxMemoryMB: number;
	maxDiskPerVMGB: number;
	maxDisksPerVM: number;
	maxNetworkCards: number;
	maxSnapshots: number;
	isolationVlanTag: number;
	/** 0 or absent when a new VM does not expire. */
	leaseDays?: number;
	leaseGraceDays?: number;
}

/** Memory for display: whole gigabytes as GB, anything else in MB. */
export function memoryLabel(memoryMB: number): string {
	return memoryMB >= 1024 && memoryMB % 1024 === 0 ? formatGB(memoryMB / 1024) : formatMB(memoryMB);
}

/** The effective UI ceiling for a gabarit field: 0 means no cap (the server
 *  enforces the same rule), so the fallback rail applies for the input's
 *  max attribute. */
export function gabaritCeiling(value: number | undefined, fallback: number): number {
	return value != null && value > 0 ? value : fallback;
}

/** The caller's pool VM count against the cluster's pool allowance.
 *  allowed is -1 for unlimited. */
export interface CatalogQuota {
	maxPoolVcpus?: number;
	maxPoolMemoryMB?: number;
	usedVcpus?: number;
	usedMemoryMB?: number;
	used: number;
	allowed: number;
}

/** One approved node's configured aggregate capacité, live usage, and
 *  physical facts. Absent from `nodeCapacities` for a node with no
 *  capacité configured. */
export interface CatalogNodeCapacity {
	node: string;
	maxVMs: number;
	maxVCPUs: number;
	maxRAMGB: number;
	maxDiskGB: number;
	usedVMs: number;
	usedVCPUs: number;
	usedRAMGB: number;
	physicalVCPUs: number;
	physicalRAMGB: number;
}

export interface VmCreateCatalog {
	privateNetwork?: { name: string; subnet: string };
	cluster: string;
	nodes: string[];
	/** Ready nodes the cluster does not report online: shown, not selectable. */
	unavailableNodes?: string[];
	storages: CatalogStorage[];
	bridges: CatalogBridge[];
	isos: CatalogISO[];
	profiles: CatalogProfile[];
	templates: CatalogTemplate[];
	tags: CatalogTag[];
	gabarit?: CatalogGabarit;
	quota?: CatalogQuota;
	nodeCapacities?: CatalogNodeCapacity[];
	/** Per-bus disk capacity served by the server (vm.BusCapacity) - the same
	 *  numbers AddDisk uses, so the wizard never derives its own. */
	busSlots?: Record<string, number>;
}

/** One network interface card in the creation request (US2/D3a). */
export interface NICRequest {
	bridge: string;
	model: string;
}

/** One editable NIC row in the form's local state (US2/D3a). The shape
 *  mirrors NICRequest but is a distinct type so the form owns its model. */
export interface NICRow {
	bridge: string;
	model: string;
}

/** The disk buses the server accepts (vm.BusCapacity). Keep in sync. */
export const DISK_BUSES = ['virtio', 'scsi', 'sata', 'ide'] as const;
export type DiskBus = (typeof DISK_BUSES)[number];

/** One extra disk row in the form's local state. The boot disk keeps its
 *  own fields (diskBus/diskStorage/diskSizeGB), so a row is always an
 *  extra - mirroring the request where `disk` is the boot disk and
 *  `disks` the extras. */
export interface DiskRow {
	bus: string;
	storage: string;
	sizeGB: number;
}

/** One disk of the creation request: `disk` is the boot disk, `disks`
 *  the extras. The server rejects extras beside a profile; template clones
 *  write them after the clone because the clone call cannot carry them. */
export interface DiskRequest {
	bus?: string;
	storage?: string;
	sizeGB?: number;
}

/** The single request shape both modes POST (FR-001) - no pool, no mode.
 *  The VM source is either an ISO (iso field) or a Proxmox template
 *  (templateId field), never both (US2/issue-02 D2a). */
export interface VMCreateRequest {
	cluster: string;
	name: string;
	profileId?: string;
	node?: string;
	tags?: string[];
	sockets?: number;
	cpuCores?: number;
	memoryMB?: number;
	disk?: DiskRequest;
	disks?: DiskRequest[];
	network?: NICRequest[];
	iso?: { storage: string; file: string };
	/** Guest OS (ISO path only; omitted for template clones). Server default l26. */
	ostype?: OSType;
	templateId?: number;
	uefi?: boolean;
	tpm?: boolean;
	startAfterCreate?: boolean;
	privateNetwork?: boolean;
	/** First account of the clone (cloud-init templates only). */
	cloudInit?: CloudInitRequest;
}

export interface VmCreateAccepted {
	cluster: string;
	vmid: number;
	name: string;
	node: string;
	upid: string;
	/** Set for a clone: its id in GET /api/v1/vm-creations. */
	creationId?: number;
	expectedStatus?: 'running' | 'stopped';
}

export type CreateMode = 'simple' | 'detailed';

/** The VM source type (US2/issue-02 D2a): 'iso' for OS without templates
 *  (Windows, appliances) or 'template' for a Proxmox template clone.
 *  The two are mutually exclusive - the server rejects a request carrying
 *  more than one. */
export type VmSource = 'iso' | 'template';

/** Simple-mode source (V08): the user can either pick a size profile or
 *  clone from an approved Proxmox template. This is a UI-only distinction;
 *  the request still carries profileId or templateId. */
export type SimpleSource = 'profile' | 'template';

/** Guest OS families the server accepts for an ISO create (Proxmox ostype).
 *  Mirrors the server allowlist in vm/create.go; keep them in sync. */
export const OS_TYPES = ['l26', 'win10', 'win11'] as const;
export type OSType = (typeof OS_TYPES)[number];

/** Server error codes with fixed, non-parameterized text (server/internal/httpapi/vm_create.go). */
const FIXED_SUBMIT_ERRORS: Partial<Record<string, () => string>> = {
	privileges_unavailable: m['vms.create.unavailable'],
	admin_cannot_create: m['vms.create.adminBlocked'],
	no_pool: m['vms.create.errorNoPool'],
	invalid_name: m['vms.create.errorInvalidName'],
	name_taken: m['vms.create.errorNameTaken'],
	invalid_source: m['vms.create.errorInvalidSource'],
	invalid_request: m['vms.create.errorInvalidRequest'],
	invalid_cloudinit: m['vms.create.login.errorRejected'],
	no_free_address: m['error.no_free_address'],
	private_network_unavailable: m['privateNetworks.error'],
	network_cards_exceed_limit: m['privateNetworks.limit'],
	disk_reduction: m['vms.create.errorDiskReduction'],
	bus_full: m['vms.create.errorBusFull'],
	insufficient_disk_space: m['vms.create.errorInsufficientDiskSpace'],
	cluster_error: m['vms.create.errorClusterRejected'],
	internal_error: m['vms.create.errorInternal']
};

/** Maps a server capacity dimension string ("vms"/"vcpu"/"ram"/"disk") to its
 *  localized label. The server emits "vcpu" (singular) for the vCPUs dimension
 *  (server/internal/policy/policy.go: dimensionVCPU). */
const CAPACITY_DIMENSION_LABELS: Record<string, () => string> = {
	vms: m['vms.create.capacityDimension.vms'],
	vcpu: m['vms.create.capacityDimension.vcpu'],
	ram: m['vms.create.capacityDimension.ram'],
	disk: m['vms.create.capacityDimension.disk']
};

/** Maps a server gabarit field name to its localized label
 *  (server/internal/policy/guards.go: GabaritExceededError.Field). */
const GABARIT_FIELD_LABELS: Record<string, () => string> = {
	sockets: m['vms.create.fieldLabel.sockets'],
	cores: m['vms.create.fieldLabel.cores'],
	memoryMB: m['vms.create.fieldLabel.memoryMB'],
	diskGB: m['vms.create.fieldLabel.diskGB'],
	diskCount: m['vms.create.fieldLabel.diskCount'],
	networkCards: m['vms.create.fieldLabel.networkCards']
};

/** Parses the server's "node %q %s capacity (%d) would be exceeded" message
 *  into a localized string. The dimension word is one of vms/vcpu/ram/disk. */
function translateCapacityExceeded(message: string): string {
	// Message shape: node "miniquarium" disk capacity (48) would be exceeded
	const match = message.match(/^node "([^"]+)" (\w+) capacity \((\d+)\) would be exceeded$/);
	if (!match) return m['vms.create.errorCreation']();
	const node = match[1] ?? '';
	const dimension = match[2] ?? '';
	const max = match[3] ?? '0';
	const dimensionLabel = CAPACITY_DIMENSION_LABELS[dimension]?.() ?? dimension;
	return m['vms.create.errorCapacityExceeded']({ node, dimension: dimensionLabel, max: Number(max) });
}

/** Parses the server's `pool "p" already holds %d of %d allowed VMs` message
 *  into a localized string. */
function translateQuotaExceeded(message: string): string {
	const match = message.match(/already holds (\d+) of (\d+) allowed VMs$/);
	if (!match) return m['vms.create.errorCreation']();
	const used = match[1] ?? '0';
	const allowed = match[2] ?? '0';
	return m['vms.create.errorQuotaExceeded']({ used: Number(used), allowed: Number(allowed) });
}

/** Parses the server's gabarit error messages into a localized string. The
 *  server emits per-field shapes: "disk size (N GB) exceeds the configured
 *  gabarit (M GB)", "memory (N MB) exceeds ...", "network cards (N) exceed
 *  ...", and a generic "%s (N) exceeds the configured gabarit (M)". */
function translateGabaritExceeded(message: string): string {
	const patterns: Array<{ re: RegExp; field: string; requestedGroup: number; maximumGroup: number }> = [
		{ re: /^disk size \((\d+) GB\) exceeds the configured gabarit \((\d+) GB\)$/, field: 'diskGB', requestedGroup: 1, maximumGroup: 2 },
		{ re: /^memory \((\d+) MB\) exceeds the configured gabarit \((\d+) MB\)$/, field: 'memoryMB', requestedGroup: 1, maximumGroup: 2 },
		{ re: /^disk count \((\d+)\) exceeds the configured gabarit \((\d+)\)$/, field: 'diskCount', requestedGroup: 1, maximumGroup: 2 },
		{ re: /^network cards \((\d+)\) exceed the configured gabarit \((\d+)\)$/, field: 'networkCards', requestedGroup: 1, maximumGroup: 2 },
		{ re: /^(\w+) \((\d+)\) exceeds the configured gabarit \((\d+)\)$/, field: '', requestedGroup: 2, maximumGroup: 3 }
	];
	for (const { re, field, requestedGroup, maximumGroup } of patterns) {
		const match = message.match(re);
		if (!match) continue;
		const fieldName = field || (match[1] ?? '');
		const fieldLabel = GABARIT_FIELD_LABELS[fieldName]?.() ?? fieldName;
		return m['vms.create.errorGabaritExceeded']({
			field: fieldLabel,
			requested: Number(match[requestedGroup] ?? '0'),
			maximum: Number(match[maximumGroup] ?? '0')
		});
	}
	return m['vms.create.errorCreation']();
}

/** Parses the server's out-of-range messages into a localized string. The
 *  server emits "%w: cpuCores must be between %d and %d" (and memoryMB/disk
 *  sizeGB variants) - server/internal/vm/create.go. */
function translateOutOfRange(message: string): string {
	const match = message.match(/^(\w+) must be between (\d+) and (\d+)$/);
	if (!match) return m['vms.create.errorCreation']();
	const field = match[1] ?? '';
	const min = match[2] ?? '0';
	const max = match[3] ?? '0';
	const fieldLabel = GABARIT_FIELD_LABELS[field]?.() ?? field;
	return m['vms.create.errorOutOfRange']({ field: fieldLabel, min: Number(min), max: Number(max) });
}

/** Server error codes whose message body needs structured parsing into a
 *  localized string (the server sends free text, not structured fields). */
const DYNAMIC_SUBMIT_ERRORS: Record<string, (message: string) => string> = {
	capacity_exceeded: translateCapacityExceeded,
	resource_quota_exceeded: () => m['quota.exceeded'](),
	quota_exceeded: translateQuotaExceeded,
	gabarit_exceeded: translateGabaritExceeded,
	out_of_range: translateOutOfRange
};

/** "not_approved" messages (server/internal/vm/create.go) all share the
 *  "not approved for this cluster: <detail>" shape - parsed here since the
 *  server sends free text, not a structured code per resource kind. */
const NOT_APPROVED_DETAILS: Array<{ re: RegExp; translate: (match: RegExpMatchArray) => string }> = [
	{
		re: /^template vmid (\d+) is not approved for this cluster$/,
		translate: (match) => m['vms.create.errorNotApprovedTemplate']({ template: match[1] ?? '' })
	},
	{
		re: /^profile "(.+)" is not approved for this cluster$/,
		translate: (match) => m['vms.create.errorNotApprovedProfile']({ profile: match[1] ?? '' })
	},
	{ re: /^no approved node in catalog$/, translate: () => m['vms.create.errorNoApprovedNode']() },
	{
		re: /^no approved storage on node "(.+)"$/,
		translate: (match) => m['vms.create.errorNoApprovedStorageOnNode']({ node: match[1] ?? '' })
	},
	{
		re: /^no approved bridge on node "(.+)"$/,
		translate: (match) => m['vms.create.errorNoApprovedBridgeOnNode']({ node: match[1] ?? '' })
	},
	{
		re: /^network model "(.+)"$/,
		translate: (match) => m['vms.create.errorNotApprovedNetworkModel']({ model: match[1] ?? '' })
	},
	{
		re: /^storage "(.+)" on node "(.+)"$/,
		translate: (match) => m['vms.create.errorNotApprovedStorage']({ storage: match[1] ?? '', node: match[2] ?? '' })
	},
	{
		re: /^bridge "(.+)" on node "(.+)"$/,
		translate: (match) => m['vms.create.errorNotApprovedBridge']({ bridge: match[1] ?? '', node: match[2] ?? '' })
	},
	{
		re: /^iso "(.+)" on storage "(.+)" on node "(.+)"$/,
		translate: (match) => m['vms.create.errorNotApprovedIso']({ file: match[1] ?? '', storage: match[2] ?? '', node: match[3] ?? '' })
	},
	{
		re: /^no approved node holds iso "(.+)" on storage "(.+)"$/,
		translate: (match) => m['vms.create.errorNoNodeHoldsIso']({ file: match[1] ?? '', storage: match[2] ?? '' })
	},
	{
		re: /^node "(.+)"$/,
		translate: (match) => m['vms.create.errorNotApprovedNode']({ node: match[1] ?? '' })
	}
];

function translateNotApproved(message: string): string {
	const detail = message.replace(/^not approved for this cluster: /, '');
	for (const { re, translate } of NOT_APPROVED_DETAILS) {
		const match = detail.match(re);
		if (match) return translate(match);
	}
	return m['vms.create.errorNotApprovedGeneric']();
}

const PLACEMENT_ERROR_CODES = new Set(['not_approved', 'capacity_exceeded', 'insufficient_disk_space', 'cluster_error']);

/** Translates a VM-create submit failure - never shows the server's raw
 *  English message. */
function translateSubmitError(error: unknown, mode: CreateMode): string {
	if (!(error instanceof ApiRequestError)) return m['vms.create.errorCreation']();
	// Simple mode never shows nodes, storages or bridges, so placement failures get one plain sentence with a next step.
	if (mode === 'simple' && PLACEMENT_ERROR_CODES.has(error.code)) return m['vms.create.errorPlacementSimple']();
	if (error.code === 'not_approved') return translateNotApproved(error.serverMessage);
	const dynamic = DYNAMIC_SUBMIT_ERRORS[error.code];
	if (dynamic) return dynamic(error.serverMessage);
	return (FIXED_SUBMIT_ERRORS[error.code] ?? m['vms.create.errorCreation'])();
}

/**
 * Create-form state (V08/V09): the form's own local edits are ordinary
 * mutable $state; the fetched catalog is an API response and stays $state.raw.
 * One store instance per create screen, via context.
 */
export class VmCreateStore {
	catalog = $state.raw<VmCreateCatalog | null>(null);
	catalogError = $state.raw<string | null>(null);
	submitting = $state.raw(false);
	submitError = $state.raw<string | null>(null);
	clusterOptions = $state.raw<ClusterOption[]>([]);
	/** True when the user has clusters but an admin closed VM creation on all of them. */
	creationClosed = $state(false);
	cluster = $state.raw('');
	/** Latest-wins guards: a slow response for a previously selected cluster
	 *  must not overwrite the state of the cluster selected since. */
	#catalogRequestId = 0;
	#machinesRequestId = 0;

	mode = $state<CreateMode>('simple');
	name = $state('');
	profileId = $state('');
	node = $state('');
	nodeAdjusted = $state(false);
	storage = $state('');
	storageAdjusted = $state(false);
	tagsInput = $state('');
	cpuCores = $state(1);
	sockets = $state(1);
	memoryMB = $state(2048);
	diskSizeGB = $state(20);
	diskStorage = $state('');
	/** Boot disk bus (detailed ISO creates). 'scsi' is the server default. */
	diskBus = $state<DiskBus>('scsi');
	/** Extra disks after the boot disk (detailed creates). Template clones
	 *  write them after the clone; profiles still resolve the whole layout. */
	extraDisks = $state<DiskRow[]>([]);
	/** Multi-NIC rows (US2/D3a). Simple mode uses nics[0] only; detailed
	 *  mode allows add/remove up to gabarit.maxNetworkCards. */
	nics = $state<NICRow[]>([{ bridge: '', model: 'virtio' }]);
	isoFile = $state('');
	/** US2/issue-02: the VM source - 'iso' (default, preserves existing
	 *  behaviour) or 'template' (clone from an approved Proxmox template).
	 *  When 'template' is selected, the node selector is hidden (D2b: the
	 *  clone stays on the template's node). */
	sourceType = $state<VmSource>('iso');
	/** Simple-mode source (V08): 'profile' (predefined size) or 'template'
	 *  (clone from an approved Proxmox template). Profile is the default
	 *  because it matches the original simple workflow. */
	simpleSource = $state<SimpleSource>('profile');
	templateId = $state(0);
	/** Issue 04: the selected template's disk floor. 0 when no template is
	 *  selected - the disk size may never drop below it (Proxmox cannot
	 *  shrink a clone's source disk). */
	templateMinDiskGB = $state(0);
	startAfterCreate = $state(true);
	privateNetwork = $state(false);
	/** Login of the clone; only sent when the template supports it. */
	loginUser = $state('');
	loginPassword = $state('');
	loginSshKeys = $state('');
	/** US6/issue-06: UEFI (bios=ovmf + q35 + efidisk0) and TPM 2.0 -
	 *  available in both modes. UEFI defaults on (modern OSes expect UEFI
	 *  boot); TPM stays opt-in and requires UEFI (the server rejects
	 *  TPM-without-UEFI with ErrInvalidRequest). There is no Secure Boot
	 *  option: the EFI disk is always created with an empty key store, since
	 *  most Linux ISOs ship an unsigned bootloader that Secure Boot refuses
	 *  to run, leaving the guest stuck in the UEFI shell. */
	uefi = $state(true);
	tpm = $state(false);
	/** Guest OS for ISO creates. Windows 11 Setup requires UEFI + TPM 2.0, so
	 *  picking win11 turns both on (see setOSType). */
	ostype = $state<OSType>('l26');
	/** The user's machines on the selected cluster (vmid + name), loaded
	 *  with the catalog so the form can refuse a duplicate name before
	 *  submitting (DESIGN.md §7, no duplicate on an uncertain outcome). The
	 *  server's name_taken check stays the real guard. */
	existingMachines = $state.raw<readonly { vmid: number; name: string }[]>([]);

	/** Fetches the multi-cluster options and defaults to the first one, matching
	 *  the login page's cluster picker (must run before loadCatalog when the
	 *  deployment has more than one cluster - the catalog needs one to target). */
	async loadClusters(principal: { isAdmin: boolean; cluster: string } | null = null): Promise<void> {
		try {
			const reachable = pinnedClusterOptions(await fetchClusterOptions(), principal);
			this.clusterOptions = reachable.filter((option) => option.vmCreationEnabled !== false);
			this.creationClosed = reachable.length > 0 && this.clusterOptions.length === 0;
		} catch {
			this.clusterOptions = [];
		}
		const first = this.clusterOptions[0];
		if (first && this.cluster === '') this.cluster = first.name;
	}

	setCluster(name: string): void {
		this.cluster = name;
		this.catalog = null;
		this.privateNetwork = false;
		void this.loadCatalog();
		void this.loadExistingMachines();
	}

	/** The cluster's human-readable name for display - never the raw internal
	 *  id (which may be an opaque string like "default" that means nothing to
	 *  the operator; the id is only ever meaningful as an API parameter). */
	clusterDisplayName(): string {
		const clusterId = this.catalog?.cluster ?? this.cluster;
		const option = this.clusterOptions.find((candidate) => candidate.name === clusterId);
		return option?.displayName || clusterId;
	}

	/** Fetch the approved-resource catalog for the selected cluster (FR-002). */
	async loadCatalog(): Promise<void> {
		const requestId = ++this.#catalogRequestId;
		this.catalogError = null;
		try {
			const path =
				this.cluster === ''
					? '/api/v1/vm-create/catalog'
					: `/api/v1/vm-create/catalog?cluster=${encodeURIComponent(this.cluster)}`;
			const catalog = await get<VmCreateCatalog>(path);
			if (requestId === this.#catalogRequestId) this.catalog = catalog;
		} catch (error: unknown) {
			if (requestId === this.#catalogRequestId) {
				this.catalogError = error instanceof ApiRequestError ? error.message : m['vms.create.errorCatalog']();
			}
		}
	}

	/** Loads the names of the user's machines on the selected cluster.
	 *  Best-effort: a failure leaves the list empty and the server check
	 *  answers instead. */
	async loadExistingMachines(): Promise<void> {
		const requestId = ++this.#machinesRequestId;
		try {
			const query = this.cluster === '' ? '' : `&cluster=${encodeURIComponent(this.cluster)}`;
			const result = await get<{ items: { vmid: number; name: string; cluster: string }[] }>(`/api/v1/vms?pageSize=100${query}`);
			if (requestId !== this.#machinesRequestId) return;
			this.existingMachines = result.items
				.filter((item) => this.cluster === '' || item.cluster === this.cluster)
				.map((item) => ({ vmid: item.vmid, name: item.name }));
		} catch {
			if (requestId === this.#machinesRequestId) this.existingMachines = [];
		}
	}

	/** The existing machine with this name, if any (case-insensitive, like
	 *  a hostname). */
	machineNamed(name: string): { vmid: number; name: string } | null {
		const wanted = normalizeVmName(name);
		if (wanted === '') return null;
		return this.existingMachines.find((machine) => machine.name.toLowerCase() === wanted) ?? null;
	}

	/** The default node shown when the user did not adjust it (FR-010). The
	 *  server picks by capacity, so this is only exact once sent explicitly. */
	autoNode(): string {
		return this.catalog?.nodes[0] ?? '';
	}

	/** The storage the server will pick for a node when not adjusted (FR-010). */
	autoStorage(node: string): string {
		const match = this.catalog?.storages.find((storage) => storage.node === node);
		return match?.name ?? '';
	}

	effectiveNode(): string {
		// A clone stays on its template's node (templateId is reset when the source changes).
		const template = this.templateId !== 0 ? this.catalog?.templates.find((t) => t.vmid === this.templateId) : undefined;
		if (template) return template.node;
		return this.nodeAdjusted && this.node !== '' ? this.node : this.autoNode();
	}

	effectiveStorage(): string {
		if (this.storageAdjusted && this.storage !== '') return this.storage;
		return this.autoStorage(this.effectiveNode());
	}

	/** Parses tagsInput's comma-separated string into its selected tag names
	 *  (detailed mode's tag picker - FR-014: admin-created tags only). */
	selectedTags(): string[] {
		return this.tagsInput
			.split(',')
			.map((tag) => tag.trim())
			.filter((tag) => tag !== '');
	}

	toggleTag(name: string): void {
		const current = this.selectedTags();
		const next = current.includes(name) ? current.filter((tag) => tag !== name) : [...current, name];
		this.tagsInput = next.join(', ');
	}

	/** Adds a NIC row in detailed mode, up to gabarit.maxNetworkCards (US2/D3a). */
	addNIC(): void {
		const max = this.catalog?.gabarit?.maxNetworkCards ?? 4;
		if (max !== 0 && this.nics.length + Number(this.privateNetwork) >= max) return;
		this.nics.push({ bridge: '', model: this.ostype === 'l26' ? 'virtio' : 'e1000' });
	}

	/** Removes a NIC row at the given index (US2/D3a). At least one row remains. */
	removeNIC(index: number): void {
		if (this.nics.length <= 1) return;
		this.nics.splice(index, 1);
	}

	/** Windows install from ISO: every disk is pinned to SATA, because
	 *  Windows Setup cannot see a SCSI or virtio disk without the virtio-win
	 *  driver. The server applies the same rewrite (installDiskBus). */
	isWindowsInstall(): boolean {
		return this.sourceType === 'iso' && this.ostype !== 'l26';
	}

	/** The bus a disk row is sent with: SATA under the Windows pin. */
	effectiveDiskBus(bus: string): string {
		return this.isWindowsInstall() ? 'sata' : bus;
	}

	selectedTemplate(): CatalogTemplate | undefined {
		return this.templateId !== 0 ? this.catalog?.templates.find((tmpl) => tmpl.vmid === this.templateId) : undefined;
	}

	isTemplateSource(): boolean {
		return this.mode === 'simple' ? this.simpleSource === 'template' : this.sourceType === 'template';
	}

	canSetLogin(): boolean {
		return this.isTemplateSource() && this.selectedTemplate()?.cloudInitCapable === true;
	}

	#loginFields(): LoginFields {
		return { user: this.loginUser.trim(), password: this.loginPassword, sshKeys: this.loginSshKeys };
	}

	loginErrors(): LoginErrors {
		return this.canSetLogin() ? loginErrors(this.#loginFields()) : NO_LOGIN_ERRORS;
	}

	loginValid(): boolean {
		return Object.values(this.loginErrors()).every((error) => error === null);
	}

	/** The boot disk bus the clone really inherits. */
	bootDiskBus(): string {
		const template = this.isTemplateSource() ? this.selectedTemplate() : undefined;
		return template?.diskBus || this.effectiveDiskBus(this.diskBus);
	}

	/** Disks a clone inherits before the wizard adds anything. */
	inheritedDiskCount(): number {
		if (!this.isTemplateSource()) return 1;
		return Math.max(1, this.selectedTemplate()?.diskCount ?? 1);
	}

	totalDiskCount(): number {
		return this.inheritedDiskCount() + this.extraDisks.length;
	}

	/** Disk rows on a bus besides the row being edited (rowIndex -1 is the
	 *  boot disk, otherwise an index into extraDisks). A template's secondary
	 *  disks are counted on the boot bus because the catalog exposes their
	 *  count, not their distribution: conservative, and the server re-checks
	 *  the real slots after the clone. */
	disksOnBus(bus: string, rowIndex: number): number {
		let used = 0;
		if (this.isTemplateSource()) {
			if (this.bootDiskBus() === bus) {
				used = rowIndex === -1 ? this.inheritedDiskCount() - 1 : this.inheritedDiskCount();
			}
		} else if (rowIndex !== -1 && this.bootDiskBus() === bus) {
			used = 1;
		}
		this.extraDisks.forEach((extra, index) => {
			if (index !== rowIndex && this.effectiveDiskBus(extra.bus) === bus) used++;
		});
		return used;
	}

	/** Free slots on a bus for the given row (same rowIndex convention as
	 *  disksOnBus; -2 counts every row, as a not-yet-added disk would). */
	slotsRemaining(bus: string, rowIndex: number): number {
		const capacity = this.catalog?.busSlots?.[bus];
		if (capacity === undefined) return 1;
		return capacity - this.disksOnBus(bus, rowIndex);
	}

	#nextDiskBus(): DiskBus | undefined {
		const cap = this.catalog?.gabarit?.maxDisksPerVM ?? 0;
		if (cap !== 0 && this.totalDiskCount() >= cap) return undefined;
		if (this.isWindowsInstall()) return this.slotsRemaining('sata', -2) > 0 ? 'sata' : undefined;
		if (this.slotsRemaining('scsi', -2) > 0) return 'scsi';
		return DISK_BUSES.find((bus) => this.slotsRemaining(bus, -2) > 0);
	}

	canAddDisk(): boolean {
		return this.#nextDiskBus() !== undefined;
	}

	addDisk(): void {
		const bus = this.#nextDiskBus();
		if (bus === undefined) return;
		this.extraDisks.push({ bus, storage: '', sizeGB: 20 });
	}

	removeDisk(index: number): void {
		this.extraDisks.splice(index, 1);
	}

	totalDiskGB(): number {
		return this.diskSizeGB + this.extraDisks.reduce((sum, extra) => sum + extra.sizeGB, 0);
	}

	nodeCapacity(node: string): CatalogNodeCapacity | undefined {
		return this.catalog?.nodeCapacities?.find((capacity) => capacity.node === node);
	}

	/** Selects the detailed-mode VM source, clearing the other sources
	 *  (US2/issue-02 D2a mutual exclusion). */
	setSourceType(source: VmSource): void {
		this.sourceType = source;
		if (source !== 'iso') this.isoFile = '';
		if (source !== 'template') {
			this.templateId = 0;
			this.templateMinDiskGB = 0;
		}
	}

	/** Selects the simple-mode source, clearing the other sources. Unlike the
	 *  detailed source, an ISO is not a simple source of its own - it is an
	 *  optional add-on of the profile source, so only the non-profile sources
	 *  clear it. */
	setSimpleSource(source: SimpleSource): void {
		this.simpleSource = source;
		if (source !== 'template') {
			this.templateId = 0;
			this.templateMinDiskGB = 0;
		}
		if (source !== 'profile') this.isoFile = '';
	}

	/** Picks the guest OS. win11 defaults UEFI and TPM on; switching back
	 *  leaves the checkboxes as the user set them. */
	setOSType(ostype: OSType): void {
		const wasWindows = this.ostype !== 'l26';
		const isWindows = ostype !== 'l26';
		// Windows has no virtio network driver out of the box.
		if (isWindows && !wasWindows) {
			this.nics = this.nics.map((nic) => (nic.model === 'virtio' ? { ...nic, model: 'e1000' } : nic));
		} else if (wasWindows && !isWindows) {
			this.nics = this.nics.map((nic) => (nic.model === 'e1000' ? { ...nic, model: 'virtio' } : nic));
		}
		this.ostype = ostype;
		if (ostype === 'win11') {
			this.uefi = true;
			this.tpm = true;
		}
	}

	osTypeOptions(): { value: OSType; label: string }[] {
		return [
			{ value: 'l26', label: m['vms.create.osLinux']() },
			{ value: 'win10', label: m['vms.create.osWin10']() },
			{ value: 'win11', label: m['vms.create.osWin11']() }
		];
	}

	hasProfiles(): boolean {
		return (this.catalog?.profiles ?? []).length > 0;
	}

	/** Builds the outgoing request for simple mode: profile-driven or a
	 *  template clone, with the auto-selections sent explicitly when the user
	 *  adjusted them (V08). */
	buildRequest(): VMCreateRequest {
		const request: VMCreateRequest = {
			cluster: this.cluster === '' ? (this.catalog?.cluster ?? '') : this.cluster,
			name: normalizeVmName(this.name),
			startAfterCreate: this.startAfterCreate
		};
		if (this.privateNetwork && this.catalog?.privateNetwork) request.privateNetwork = true;
		// Tags apply to every source and mode, so they are set before the branches.
		const tags = this.selectedTags();
		if (tags.length > 0) request.tags = tags;
		const login = this.canSetLogin() ? loginRequest(this.#loginFields()) : undefined;
		if (login !== undefined) request.cloudInit = login;
		if (this.mode === 'simple') {
			if (this.simpleSource === 'template' && this.templateId !== 0) {
				request.templateId = this.templateId;
				// No uefi or ostype field: a clone inherits the template's own firmware and OS.
				return request;
			}
			request.ostype = this.ostype;
			// Firmware is a detailed-mode choice: a value set there must not follow
			// the user here, where no control shows it. Windows 11 needs the TPM.
			request.uefi = true;
			if (this.ostype === 'win11') request.tpm = true;
			if (this.profileId !== '') request.profileId = this.profileId;
			const pinnedNode = this.nodeAdjusted ? this.effectiveNode() : '';
			if (pinnedNode !== '') request.node = pinnedNode;
			if (this.storageAdjusted && this.storage !== '') {
				request.disk = { storage: this.storage };
			}
			if (this.isoFile !== '') {
				// When the node is pinned, only an ISO on that node is valid
				// (the server rejects a mismatch with ErrNotApproved). When auto,
				// send any matching file - the server restricts candidate nodes
				// to those that hold the ISO (resolveResources/nodesWithISO).
				const iso = this.catalog?.isos.find(
					(entry) => entry.file === this.isoFile && (pinnedNode === '' || entry.node === pinnedNode)
				);
				if (iso !== undefined) request.iso = { storage: iso.storage, file: iso.file };
			}
			return request;
		}
		return this.buildDetailedRequest(request);
	}

	/** Detailed mode: every field explicit (FR-011). The source is an ISO
	 *  or a Proxmox template (US2/issue-02 D2a): when sourceType is
	 *  'template', templateId is sent and the ISO field is omitted; the node
	 *  is derived from the template (D2b) for clones, not sent. */
	buildDetailedRequest(request: VMCreateRequest): VMCreateRequest {
		request.sockets = this.sockets;
		request.cpuCores = this.cpuCores;
		request.memoryMB = this.memoryMB;
		request.disk = { storage: this.diskStorage, sizeGB: this.diskSizeGB };
		request.network = this.nics.map((nic) => ({ bridge: nic.bridge, model: nic.model }));

		if (this.sourceType === 'iso') {
			// Only an ISO boot disk may choose its bus. A clone inherits the
			// template's bus server-side, so sending it here would only add a
			// stale-client mismatch failure mode.
			request.disk.bus = this.effectiveDiskBus(this.diskBus);
		}
		if (this.extraDisks.length > 0) {
			request.disks = this.extraDisks.map((extra) => ({
				bus: this.effectiveDiskBus(extra.bus),
				storage: extra.storage,
				sizeGB: extra.sizeGB
			}));
		}

		if (this.sourceType === 'template' && this.templateId !== 0) {
			request.templateId = this.templateId;
			// D2b: the node is derived from the template server-side; do not
			// send a client-supplied node for template clones.
		} else {
			request.node = this.node;
			request.ostype = this.ostype;
			if (this.isoFile !== '') {
				const iso = this.catalog?.isos.find((entry) => entry.file === this.isoFile && entry.node === this.node);
				if (iso !== undefined) request.iso = { storage: iso.storage, file: iso.file };
			}
		}

		// US6/issue-06: UEFI is sent explicitly (true or false) so an
		// unchecked box is honored - the server defaults to UEFI=true when
		// the field is absent entirely (simple mode's template branch never
		// sends it). TPM is only sent when true; the server default is false.
		request.uefi = this.uefi;
		if (this.uefi && this.tpm) request.tpm = true;

		return request;
	}

	/** Submits the built request; returns the accepted task handle on 202. */
	async submit(): Promise<VmCreateAccepted | null> {
		// Issue 04: the client already knows the template's disk floor - 
		// reject below it locally instead of a round-trip to ErrDiskReduction.
		if (this.templateMinDiskGB > 0 && this.diskSizeGB < this.templateMinDiskGB) {
			this.submitError = m['vms.create.diskBelowTemplateMin']({ min: this.templateMinDiskGB });
			return null;
		}

		this.submitting = true;
		this.submitError = null;
		try {
			const request: VMCreateRequest = this.buildRequest();
			const accepted: VmCreateAccepted = await post<VmCreateAccepted>('/api/v1/vms', request);
			return { ...accepted, expectedStatus: request.startAfterCreate ? 'running' : 'stopped' };
		} catch (error: unknown) {
			this.submitError = translateSubmitError(error, this.mode);
			return null;
		} finally {
			this.submitting = false;
		}
	}
}

const VM_CREATE_CONTEXT_KEY = Symbol('vm-create');

/** Called once, by the create route. */
export function setVmCreateContext(): VmCreateStore {
	const store = new VmCreateStore();
	setContext(VM_CREATE_CONTEXT_KEY, store);
	return store;
}

export function getVmCreateContext(): VmCreateStore {
	return getContext<VmCreateStore>(VM_CREATE_CONTEXT_KEY);
}
