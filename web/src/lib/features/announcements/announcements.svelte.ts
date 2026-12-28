import { getContext, setContext } from 'svelte';
import { get } from '#lib/shared/api/client.js';

export type AnnouncementSeverity = 'info' | 'warning' | 'critical';

/** A banner to show now (GET /api/v1/announcements). */
export interface Announcement {
	id: number;
	message: string;
	severity: AnnouncementSeverity;
	dismissible: boolean;
	updatedAt: string;
}

export interface Maintenance {
	message: string;
	/** Expected end, null when none was given. */
	endsAt: string | null;
	/** PVMSS_MAINTENANCE_DISABLED lets users in; only administrators see it. */
	overridden: boolean;
}

export interface ActiveAnnouncements {
	maintenance: Maintenance | null;
	announcements: Announcement[];
}

export type AnnouncementsFetcher = () => Promise<ActiveAnnouncements>;

const POLL_INTERVAL_MS = 30_000;
const DISMISSED_KEY = 'pvmss-dismissed-announcements-v1';
const DISMISSED_LIMIT = 50;

/** An edited announcement gets a new key, so it shows again. */
function dismissKey(item: Announcement): string {
	return `${item.id}@${item.updatedAt}`;
}

function readDismissed(): readonly string[] {
	try {
		const parsed: unknown = JSON.parse(localStorage.getItem(DISMISSED_KEY) ?? '[]');
		return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === 'string') : [];
	} catch {
		return [];
	}
}

/**
 * AnnouncementsState polls the running maintenance and the banners to show.
 * A failed poll keeps the last answer: losing the network must not hide a
 * maintenance or invent its end.
 */
export class AnnouncementsState {
	#active = $state.raw<ActiveAnnouncements>({ maintenance: null, announcements: [] });
	#dismissed = $state.raw<readonly string[]>(readDismissed());
	#timer: ReturnType<typeof setInterval> | null = null;
	#latest = 0;
	readonly #fetcher: AnnouncementsFetcher;

	constructor(fetcher: AnnouncementsFetcher = () => get<ActiveAnnouncements>('/api/v1/announcements')) {
		this.#fetcher = fetcher;
	}

	get maintenance(): Maintenance | null {
		return this.#active.maintenance;
	}

	/** Banners to show, without the ones dismissed in this browser. */
	get visible(): Announcement[] {
		return this.#active.announcements.filter((item) => !item.dismissible || !this.#dismissed.includes(dismissKey(item)));
	}

	dismiss(item: Announcement): void {
		this.#dismissed = [...this.#dismissed, dismissKey(item)].slice(-DISMISSED_LIMIT);
		try {
			localStorage.setItem(DISMISSED_KEY, JSON.stringify(this.#dismissed));
		} catch {
			// Blocked storage: the banner stays hidden until the page reloads.
		}
	}

	async refresh(): Promise<void> {
		const request = ++this.#latest;
		try {
			const active = await this.#fetcher();
			// A slower, older answer must not undo a newer one.
			if (request === this.#latest) this.#active = active;
		} catch {
			// Kept as is; the next poll retries.
		}
	}

	start(): void {
		void this.refresh();
		this.#timer = setInterval(this.#poll, POLL_INTERVAL_MS);
		document.addEventListener('visibilitychange', this.#poll);
	}

	stop(): void {
		if (this.#timer !== null) clearInterval(this.#timer);
		this.#timer = null;
		document.removeEventListener('visibilitychange', this.#poll);
	}

	readonly #poll = (): void => {
		if (document.visibilityState !== 'hidden') void this.refresh();
	};
}

const ANNOUNCEMENTS_CONTEXT_KEY = Symbol('announcements');

/** Called once by the app shell layout. */
export function setAnnouncementsContext(fetcher?: AnnouncementsFetcher): AnnouncementsState {
	const state = new AnnouncementsState(fetcher);
	setContext(ANNOUNCEMENTS_CONTEXT_KEY, state);
	return state;
}

export function getAnnouncementsContext(): AnnouncementsState {
	return getContext<AnnouncementsState>(ANNOUNCEMENTS_CONTEXT_KEY);
}
