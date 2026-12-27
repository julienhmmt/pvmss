import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import type { Principal } from '#lib/features/auth/login.svelte.js';
import AnnouncementBannerHarness from './AnnouncementBannerHarness.test.svelte';
import MaintenanceScreen from './MaintenanceScreen.svelte';
import { AnnouncementsState, type ActiveAnnouncements, type Announcement, type Maintenance } from './announcements.svelte';

const notice: Announcement = { id: 1, message: 'Works tonight', severity: 'info', dismissible: true, updatedAt: '2027-01-01T00:00:00Z' };
const maintenance: Maintenance = { message: 'Upgrading', endsAt: null, overridden: false };
const answer = (over: Partial<ActiveAnnouncements> = {}): ActiveAnnouncements => ({ maintenance: null, announcements: [], ...over });

beforeAll(() => setLocale('en', { reload: false }));
beforeEach(() => localStorage.clear());

describe('AnnouncementsState', () => {
	it('keeps the last answer when a poll fails', async () => {
		const fetcher = vi.fn().mockResolvedValueOnce(answer({ maintenance })).mockRejectedValueOnce(new Error('offline'));
		const state = new AnnouncementsState(fetcher);
		await state.refresh();
		await state.refresh();
		expect(state.maintenance).toEqual(maintenance);
	});

	it('ignores an older answer that arrives last', async () => {
		let release!: (value: ActiveAnnouncements) => void;
		const slow = new Promise<ActiveAnnouncements>((resolve) => (release = resolve));
		const state = new AnnouncementsState(vi.fn().mockReturnValueOnce(slow).mockResolvedValueOnce(answer({ maintenance })));
		const first = state.refresh();
		await state.refresh();
		release(answer());
		await first;
		expect(state.maintenance).toEqual(maintenance);
	});

	it('remembers a dismissal until the announcement is edited', async () => {
		const state = new AnnouncementsState(() => Promise.resolve(answer({ announcements: [notice] })));
		await state.refresh();
		state.dismiss(notice);
		expect(state.visible).toEqual([]);

		const edited = { ...notice, updatedAt: '2027-01-02T00:00:00Z' };
		const reloaded = new AnnouncementsState(() => Promise.resolve(answer({ announcements: [notice, edited] })));
		await reloaded.refresh();
		expect(reloaded.visible).toEqual([edited]);
	});

	it('always shows an announcement that may not be dismissed', async () => {
		const state = new AnnouncementsState(() => Promise.resolve(answer({ announcements: [{ ...notice, dismissible: false }] })));
		await state.refresh();
		state.dismiss(notice);
		expect(state.visible).toHaveLength(1);
	});

	it('polls until stopped', () => {
		vi.useFakeTimers();
		const fetcher = vi.fn().mockResolvedValue(answer());
		const state = new AnnouncementsState(fetcher);
		state.start();
		vi.advanceTimersByTime(60_000);
		expect(fetcher).toHaveBeenCalledTimes(3);
		state.stop();
		vi.advanceTimersByTime(60_000);
		expect(fetcher).toHaveBeenCalledTimes(3);
		vi.useRealTimers();
	});
});

describe('AnnouncementBanner', () => {
	let component: ReturnType<typeof mount> | null = null;
	afterEach(async () => {
		if (component) await unmount(component);
		component = null;
	});

	async function render(active: ActiveAnnouncements, principal: Partial<Principal> | null): Promise<void> {
		component = mount(AnnouncementBannerHarness, { target: document.body, props: { active, principal: principal as Principal | null } });
		await vi.waitFor(() => {
			flushSync();
			expect(document.body.textContent).not.toBe('');
		});
	}
	const banner = (): Element | null => document.querySelector('[data-testid="maintenance-banner"]');

	it('hides a dismissed announcement', async () => {
		await render(answer({ announcements: [notice] }), null);
		expect(document.body.textContent).toContain('Works tonight');
		document.querySelector<HTMLButtonElement>('button[aria-label="Dismiss this announcement"]')!.click();
		flushSync();
		expect(document.querySelector('[data-testid="announcement"]')).toBeNull();
	});

	it('tells administrators the mode is on, with no way to dismiss it', async () => {
		await render(answer({ maintenance }), { username: 'admin', isAdmin: true, provider: 'bootstrap' });
		expect(banner()?.textContent).toContain('users are blocked');
		expect(banner()?.querySelector('a')?.getAttribute('href')).toBe('/admin/announcements');
		expect(banner()?.querySelector('button')).toBeNull();
	});

	it('gives an operator no link to a page they cannot open', async () => {
		await render(answer({ maintenance }), { username: 'op', isAdmin: true, provider: 'local', role: 'operator' });
		expect(banner()?.textContent).toContain('users are blocked');
		expect(banner()?.querySelector('a')).toBeNull();
	});

	it('says so when the environment lets users in', async () => {
		await render(answer({ maintenance: { ...maintenance, overridden: true } }), { username: 'admin', isAdmin: true, provider: 'bootstrap' });
		expect(banner()?.textContent).toContain('PVMSS_MAINTENANCE_DISABLED');
	});

	it('tells a visitor on the sign-in page who can sign in', async () => {
		await render(answer({ maintenance }), null);
		expect(banner()?.textContent).toContain('Only administrators can sign in');
	});
});

describe('MaintenanceScreen', () => {
	it.each([
		[null, 'No end time was announced.'],
		['2027-01-02T10:00:00Z', 'Expected end:']
	])('shows the message and the end %s', async (endsAt, expected) => {
		// The message is plain text: markup must not be interpreted.
		const component = mount(MaintenanceScreen, { target: document.body, props: { maintenance: { message: '<b>Upgrading</b>', endsAt, overridden: false } } });
		flushSync();
		expect(document.body.textContent).toContain('<b>Upgrading</b>');
		expect(document.body.textContent).toContain(expected);
		expect(document.querySelector('main a')?.getAttribute('href')).toBe('/login');
		await unmount(component);
	});
});
