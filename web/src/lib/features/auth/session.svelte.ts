import { m } from '#lib/paraglide/messages.js';
import { ApiRequestError, get, post } from '#lib/shared/api/client.js';
import { setContext, getContext } from 'svelte';
import type { AdminRole } from './roles.js';
import type { Principal } from './login.svelte';

/** SessionStore fetches the current principal from /api/v1/auth/me and exposes
 * the admin flag for the (admin) route group's layout guard. This is a frontend
 * convenience - the server-side RequireAdmin middleware is
 * the real gate.
 */
export class SessionStore {
	principal = $state.raw<Principal | null>(null);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);

	async load(): Promise<void> {
		this.loading = true;
		this.error = null;
		try {
			this.principal = await get<Principal>('/api/v1/auth/me');
		} catch (error) {
			if (error instanceof ApiRequestError && error.status === 401) {
				this.principal = null;
			} else {
				this.error = m['auth.sessionUnavailable']();
			}
		} finally {
			this.loading = false;
		}
	}

	/** Revokes the browser session server-side and clears local state. */
	async logout(): Promise<void> {
		this.loading = true;
		this.error = null;
		// Cleared first: a poll answered 401 while the session is being revoked
		// must not read as an expiry.
		this.principal = null;
		try {
			await post<void>('/api/v1/auth/logout');
		} catch (error: unknown) {
			this.error = error instanceof Error ? error.message : 'logout failed';
		} finally {
			this.principal = null;
			this.loading = false;
		}
	}

	/** Drops a principal whose session the server no longer accepts. Returns
	 *  false when nobody was signed in, so a 401 burst, a sign-in failure or an
	 *  anonymous visitor's 401 is not treated as an expiry. */
	expire(): boolean {
		if (this.principal === null) return false;
		this.principal = null;
		return true;
	}

	get isAdmin(): boolean {
		return this.principal?.isAdmin ?? false;
	}

	get creationBlocked(): boolean {
		return this.isAdmin || this.principal?.creationBlocked === true;
	}

	get role(): AdminRole | undefined {
		if (!this.isAdmin) return undefined;
		return this.principal?.provider === 'local' && !this.isOwner ? this.principal.role ?? 'admin' : 'admin';
	}

	get restricted(): boolean {
		return this.role === 'auditor' || this.role === 'operator';
	}

	/** Ownership is independent of the delegated role. */
	get isOwner(): boolean {
		return this.principal?.isOwner ?? false;
	}
}

const SESSION_CONTEXT_KEY = Symbol('session');

export function setSessionContext(): SessionStore {
	const store = new SessionStore();
	setContext(SESSION_CONTEXT_KEY, store);
	return store;
}

export function getSessionContext(): SessionStore {
	return getContext<SessionStore>(SESSION_CONTEXT_KEY);
}
