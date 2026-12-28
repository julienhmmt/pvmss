import type { AdminRole } from './roles.js';
import { get, post, ApiRequestError } from '#lib/shared/api/client.js';
import { fetchClusterOptions, type ClusterOption } from '#lib/shared/clusters.js';
import { m } from '#lib/paraglide/messages.js';
import { newTotpSecret, totpErrorMessage } from './totp.js';

/** Server error codes (server/internal/httpapi/auth.go) mapped to translated
 * copy. Falls back to a generic translated message for unknown codes so the
 * raw English server message (e.g. "invalid credentials") is never shown. */
const KNOWN_ERROR_CODES: Partial<Record<string, () => string>> = {
	totp_expired: m['login.error.totpExpired'],
	totp_unsupported: m['login.error.totpUnsupported'],
	invalid_credentials: m['login.error.invalidCredentials'],
	rate_limited: m['error.rate_limited'],
	invalid_request: m['login.error.invalidRequest'],
	cluster_required: m['login.error.clusterRequired'],
	invalid_cluster: m['login.error.invalidCluster'],
	cluster_unavailable: m['login.error.clusterUnavailable'],
	realm_unsupported: m['login.error.realmUnsupported'],
	no_pool_access: m['login.error.noPoolAccess'],
	maintenance: m['login.error.maintenance']
};

/** Reasons the server's SSO callback puts in /login?oidc=error&reason=. */
const OIDC_ERRORS: Partial<Record<string, () => string>> = {
	cluster_required: m['login.error.clusterRequired'],
	invalid_cluster: m['login.error.invalidCluster'],
	cluster_unavailable: m['login.error.clusterUnavailable'],
	oidc_cancelled: m['login.sso.error.cancelled'],
	oidc_rejected: m['login.sso.error.rejected'],
	no_pool_access: m['login.sso.error.noAccess'],
	oidc_state_invalid: m['login.sso.error.expired'],
	rate_limited: m['login.sso.error.rateLimited']
};

export function oidcErrorMessage(reason: string | null): string {
	return (OIDC_ERRORS[reason ?? ''] ?? m['login.sso.error.generic'])();
}

function translateError(error: unknown, fallback: () => string): string {
	if (error instanceof ApiRequestError) {
		const translated = KNOWN_ERROR_CODES[error.code];
		if (translated) return translated();
	}
	return fallback();
}

export type LoginProvider = 'pve' | 'local';
/** A Proxmox password realm id: pve, pam, or a directory realm. */
export type LoginRealm = string;

export interface RealmChoice {
	name: LoginRealm;
	/** Proxmox backend type: pve, pam, ad or ldap. */
	type: string;
}

// Only pve is always open, so it alone is offered when the list is unknown.
const DEFAULT_REALMS: readonly RealmChoice[] = [{ name: 'pve', type: 'pve' }];
const LAST_REALM_KEY = 'pvmss-realm:';
const SEPARATE_REALMS: readonly LoginRealm[] = ['pve', 'pam'];
const DIRECTORY_TYPES: readonly string[] = ['ad', 'ldap'];

/** How the person signs in: PVMSS admin account, Proxmox account or directory. */
export type LoginMethod = 'local' | 'proxmox' | 'directory';

export interface Principal {
	username: string;
	displayName: string;
	pool: string;
	isAdmin: boolean;
	creationBlocked?: boolean;
	role?: AdminRole;
	cluster: string;
	clusterDisplayName: string;
	provider: 'pve' | 'local' | 'bootstrap' | 'oidc';
	isOwner: boolean;
}

export class LoginForm {
	username = $state.raw('');
	password = $state.raw('');
	challengeId = $state.raw('');
	/** Set while the cluster requires TOTP and this account has none yet. */
	enrollSecret = $state.raw('');
	notice = $state.raw<string | null>(null);
	/** Shown once after enrollment, until the user dismisses them. */
	recoveryKeys = $state.raw<string[]>([]);
	code = $state.raw('');
	// Local mode: an empty username means the bootstrap administrator ("admin"),
	// which keeps the previous single-password form working.
	localUsername = $state.raw('');
	provider = $state.raw<LoginProvider>('pve');
	realm = $state.raw<LoginRealm>('pve');
	clusters = $state.raw<ClusterOption[]>([]);
	realms = $state.raw(DEFAULT_REALMS);
	/** True when the Proxmox-side account is a directory (AD or LDAP) one. */
	directory = $state.raw(false);
	cluster = $state.raw('');
	pveDisabled = $state.raw(false);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	/** Set when the credentials were right but an admin turned the account off. */
	accountDisabled = $state.raw(false);

	/** pve and pam: accounts that live in Proxmox itself. */
	get proxmoxRealms(): RealmChoice[] {
		const rank = (r: RealmChoice) => (r.name === 'pve' ? 0 : 1);
		return this.realms.filter((r) => !DIRECTORY_TYPES.includes(r.type)).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
	}

	get directoryRealms(): RealmChoice[] {
		return this.realms.filter((r) => DIRECTORY_TYPES.includes(r.type));
	}

	get method(): LoginMethod {
		if (this.provider === 'local') return 'local';
		return this.directory ? 'directory' : 'proxmox';
	}

	/** Switches the sign-in method and lands on that method's default realm. */
	setMethod(method: LoginMethod): void {
		this.provider = method === 'local' ? 'local' : 'pve';
		this.directory = method === 'directory';
		this.error = null;
		if (method === 'local') return;
		const pool = method === 'directory' ? this.directoryRealms : this.proxmoxRealms;
		const last = localStorage.getItem(LAST_REALM_KEY + this.cluster);
		const pick = pool.find((r) => r.name === last) ?? pool.find((r) => r.name === 'pve') ?? pool[0];
		if (pick) this.realm = pick.name;
	}

	/** The account name as Proxmox will see it, shown before sign-in. */
	get accountPreview(): string {
		const name = this.username.trim();
		if (name === '') return '';
		return name.includes('@') ? name : `${name}@${this.realm}`;
	}

	setPveDisabled(value: boolean): void {
		this.pveDisabled = value;
	}

	async loadClusters(): Promise<void> {
		try {
			this.clusters = await fetchClusterOptions();
			const first = this.clusters[0];
			if (first && this.cluster === '') this.cluster = first.name;
		} catch {
			this.clusters = [];
		}
	}

	/** The selected cluster's password realms. Only pve remains when unknown. */
	async loadRealms(restoreMethod = true): Promise<void> {
		const cluster = this.cluster;
		this.realm = 'pve';
		this.realms = DEFAULT_REALMS;
		try {
			const query = cluster === '' ? '' : `?cluster=${encodeURIComponent(cluster)}`;
			const realms = await get<RealmChoice[]>(`/api/v1/auth/realms${query}`);
			// A slower answer for a previously selected cluster is dropped.
			if (cluster !== this.cluster || !Array.isArray(realms) || realms.length === 0) return;
			this.realms = realms;
			// A returning user finds the account type they chose last time.
			const last = localStorage.getItem(LAST_REALM_KEY + cluster);
			const known = realms.find((r) => r.name === last) ?? realms.find((r) => r.name === 'pve') ?? realms[0];
			if (!known) return;
			if (restoreMethod) this.directory = DIRECTORY_TYPES.includes(known.type);
			// Otherwise the chosen method stays (admin page): pick a realm of that kind.
			const pool = this.directory ? this.directoryRealms : this.proxmoxRealms;
			if (pool.length === 0) this.directory = false;
			this.realm = (pool.find((r) => r.name === last) ?? pool.find((r) => r.name === 'pve') ?? pool[0] ?? known).name;
		} catch {
			// The defaults stay, and a typed user@realm still works.
		}
	}

	/** Picks a realm and remembers it for the next visit. */
	selectRealm(realm: LoginRealm): void {
		this.realm = realm;
		this.directory = DIRECTORY_TYPES.includes(this.realms.find((r) => r.name === realm)?.type ?? '');
		localStorage.setItem(LAST_REALM_KEY + this.cluster, realm);
	}

	/** An explicit @realm wins. pve and pam travel apart, others as a suffix. */
	private identity(): { username: string; realm?: LoginRealm } {
		const username = this.username;
		if (username.includes('@')) return { username };
		if (SEPARATE_REALMS.includes(this.realm)) return { username, realm: this.realm };
		return { username: `${username}@${this.realm}` };
	}

	get selectedCluster(): ClusterOption | undefined {
		return this.clusters.find((option) => option.name === this.cluster);
	}

	/** Full-page navigation target for SSO, or null when the cluster has no realm. */
	ssoUrl(next: string | null): string | null {
		const cluster = this.selectedCluster;
		if (!cluster?.oidcRealm) return null;
		const nextParam = next ? `&next=${encodeURIComponent(next)}` : '';
		return `/api/v1/auth/oidc/start?cluster=${encodeURIComponent(cluster.name)}${nextParam}`;
	}

	cancelChallenge(): void {
		const challengeId = this.challengeId;
		this.challengeId = '';
		this.code = '';
		this.error = null;
		// Best effort. The server also expires abandoned challenges.
		void post<void>('/api/v1/auth/login', { challengeId, cancel: true }).catch(() => undefined);
	}

	cancelEnrollment(): void {
		this.enrollSecret = '';
		this.code = '';
		this.password = '';
		this.error = null;
	}

	private async enroll(): Promise<void> {
		try {
			const { recoveryKeys } = await post<{ recoveryKeys: string[] }>('/api/v1/auth/totp/enroll', {
				...this.identity(),
				password: this.password,
				...(this.cluster !== '' && { cluster: this.cluster }),
				secret: this.enrollSecret,
				code: this.code
			});
			this.cancelEnrollment();
			this.recoveryKeys = recoveryKeys;
			this.notice = m['totp.setup.signIn']();
		} catch (error: unknown) {
			this.code = '';
			// Only a mistyped code keeps the same QR code on screen.
			if (!(error instanceof ApiRequestError && error.code === 'totp_invalid_code')) this.cancelEnrollment();
			this.error = totpErrorMessage(error);
		}
	}

	async submit(): Promise<Principal | null> {
		this.loading = true;
		this.error = null;
		this.accountDisabled = false;
		this.notice = null;
		try {
			if (this.enrollSecret) {
				await this.enroll();
				return null;
			}
			if (this.provider === 'local') {
				const request: { username?: string; password: string } = { password: this.password };
				const username = this.localUsername.trim();
				if (username !== '') request.username = username;
				return await post<Principal>('/api/v1/auth/admin-login', request);
			}
			if (this.pveDisabled) {
				this.error = m['login.error.clusterUnavailable']();
				return null;
			}
			const request = {
				...this.identity(),
				password: this.password,
				...(this.cluster !== '' && { cluster: this.cluster })
			};
			const challengeId = this.challengeId;
			const result = await post<Principal | { challengeId: string }>(
				'/api/v1/auth/login',
				challengeId ? { challengeId, code: this.code.trim().toLowerCase() } : request
			);
			this.code = '';
			this.password = '';
			if ('challengeId' in result) {
				this.challengeId = result.challengeId;
				if (challengeId) this.error = m['login.totpRetry']();
				return null;
			}
			this.challengeId = '';
			return result;
		} catch (error: unknown) {
			if (error instanceof ApiRequestError && error.code === 'totp_required') {
				this.enrollSecret = newTotpSecret();
				return null;
			}
			this.challengeId = '';
			this.code = '';
			this.accountDisabled = error instanceof ApiRequestError && error.code === 'account_disabled';
			this.error = translateError(error, m['login.error.generic']);
			return null;
		} finally {
			this.loading = false;
		}
	}
}
