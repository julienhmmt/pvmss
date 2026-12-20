import type { AdminRole } from './roles.js';
import { post, ApiRequestError } from '#lib/shared/api/client.js';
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
	realm_unsupported: m['login.error.realmUnsupported']
};

/** Reasons the server's SSO callback puts in /login?oidc=error&reason=. */
const OIDC_ERRORS: Partial<Record<string, () => string>> = {
	cluster_required: m['login.error.clusterRequired'],
	invalid_cluster: m['login.error.invalidCluster'],
	cluster_unavailable: m['login.error.clusterUnavailable'],
	oidc_cancelled: m['login.sso.error.cancelled'],
	oidc_rejected: m['login.sso.error.rejected'],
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
export type LoginRealm = 'pve' | 'pam';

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
	cluster = $state.raw('');
	pveDisabled = $state.raw(false);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	/** Set when the credentials were right but an admin turned the account off. */
	accountDisabled = $state.raw(false);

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
				username: this.username,
				password: this.password,
				...(this.cluster !== '' && { cluster: this.cluster }),
				...(!this.username.includes('@') && { realm: this.realm }),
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
			const username = this.username;
			const request: { username: string; password: string; cluster?: string; realm?: LoginRealm } = {
				username,
				password: this.password
			};
			if (this.cluster !== '') request.cluster = this.cluster;
			// Only send a realm for a bare username: an explicit @realm in the
			// field wins and the server rejects a contradiction.
			if (!username.includes('@')) request.realm = this.realm;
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
