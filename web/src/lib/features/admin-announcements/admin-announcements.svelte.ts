import { del, get, post, put } from '#lib/shared/api/client.js';
import type { AnnouncementSeverity } from '#lib/features/announcements/announcements.svelte.js';
import { m } from '#lib/paraglide/messages.js';

/** What the form edits; the body of POST and PUT /api/v1/admin/announcements. */
export interface AnnouncementInput {
	message: string;
	severity: AnnouncementSeverity;
	/** ISO timestamps; null leaves that side open. */
	startsAt: string | null;
	endsAt: string | null;
	enabled: boolean;
	showOnLogin: boolean;
	dismissible: boolean;
	blocksAccess: boolean;
}

export interface AdminAnnouncement extends AnnouncementInput {
	id: number;
	/** The server's verdict at the time of the request. */
	active: boolean;
	updatedBy: string;
	updatedAt: string;
}

export type AnnouncementPhase = 'active' | 'scheduled' | 'ended' | 'off';

export function announcementPhase(item: Pick<AnnouncementInput, 'enabled' | 'startsAt' | 'endsAt'>, now: number = Date.now()): AnnouncementPhase {
	if (!item.enabled) return 'off';
	if (item.endsAt !== null && Date.parse(item.endsAt) <= now) return 'ended';
	if (item.startsAt !== null && Date.parse(item.startsAt) > now) return 'scheduled';
	return 'active';
}

/** True when saving `next` locks users out right now and `previous` did not. */
export function startsBlocking(next: AnnouncementInput, previous: AnnouncementInput | null, now: number = Date.now()): boolean {
	const blocks = (item: AnnouncementInput): boolean => item.blocksAccess && announcementPhase(item, now) === 'active';
	return blocks(next) && !(previous !== null && blocks(previous));
}

/** The editable fields only: the API refuses unknown ones. */
export function toInput(item: AnnouncementInput): AnnouncementInput {
	const { message, severity, startsAt, endsAt, enabled, showOnLogin, dismissible, blocksAccess } = item;
	return { message, severity, startsAt, endsAt, enabled, showOnLogin, dismissible, blocksAccess };
}

const API_PATH = '/api/v1/admin/announcements';

export class AdminAnnouncementsStore {
	items = $state.raw<AdminAnnouncement[]>([]);
	loading = $state.raw(false);
	error = $state.raw<string | null>(null);
	saving = $state.raw(false);
	saveError = $state.raw<string | null>(null);

	async load(): Promise<void> {
		this.loading = true;
		this.error = null;
		try {
			await this.#reload();
		} catch (error: unknown) {
			this.error = error instanceof Error ? error.message : m['admin.announcements.loadError']();
		} finally {
			this.loading = false;
		}
	}

	/** Creates the announcement, or replaces `id`. */
	async save(input: AnnouncementInput, id: number | null): Promise<boolean> {
		const body = toInput(input);
		return this.#mutate(() => (id === null ? post(API_PATH, body) : put(`${API_PATH}/${id}`, body)));
	}

	async remove(id: number): Promise<boolean> {
		return this.#mutate(() => del(`${API_PATH}/${id}`));
	}

	async #reload(): Promise<void> {
		this.items = (await get<{ announcements: AdminAnnouncement[] }>(API_PATH)).announcements;
	}

	async #mutate(change: () => Promise<unknown>): Promise<boolean> {
		this.saving = true;
		this.saveError = null;
		try {
			await change();
		} catch (error: unknown) {
			this.saveError = error instanceof Error ? error.message : m['admin.announcements.saveError']();
			return false;
		} finally {
			this.saving = false;
		}
		// The change is saved: a failed reload is a list error, not a save error.
		try {
			await this.#reload();
		} catch {
			this.error = m['admin.announcements.loadError']();
		}
		return true;
	}
}
