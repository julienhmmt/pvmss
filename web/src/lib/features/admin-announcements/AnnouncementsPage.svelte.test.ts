import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import AnnouncementsPageHarness from './AnnouncementsPageHarness.test.svelte';
import { AdminAnnouncementsStore, announcementPhase, startsBlocking, type AdminAnnouncement, type AnnouncementInput } from './admin-announcements.svelte';

const item: AdminAnnouncement = {
	id: 7,
	message: 'Upgrade',
	severity: 'warning',
	startsAt: null,
	endsAt: null,
	enabled: true,
	showOnLogin: false,
	dismissible: false,
	blocksAccess: false,
	active: true,
	updatedBy: 'admin',
	updatedAt: '2027-01-01T00:00:00Z'
};
const NOW = Date.parse('2027-01-02T12:00:00Z');

describe('announcement dates', () => {
	it.each([
		[{ enabled: false }, 'off'],
		[{}, 'active'],
		[{ startsAt: '2027-01-02T12:00:01Z' }, 'scheduled'],
		[{ startsAt: '2027-01-02T12:00:00Z', endsAt: '2027-01-02T13:00:00Z' }, 'active'],
		[{ endsAt: '2027-01-02T12:00:00Z' }, 'ended']
	])('%o is %s', (over, phase) => {
		expect(announcementPhase({ ...item, ...over }, NOW)).toBe(phase);
	});

	it('asks only when users become blocked now', () => {
		const blocking: AnnouncementInput = { ...item, blocksAccess: true };
		expect(startsBlocking(blocking, null, NOW)).toBe(true);
		expect(startsBlocking(blocking, item, NOW)).toBe(true);
		expect(startsBlocking(blocking, blocking, NOW)).toBe(false);
		expect(startsBlocking({ ...blocking, startsAt: '2027-01-03T00:00:00Z' }, null, NOW)).toBe(false);
		expect(startsBlocking(item, null, NOW)).toBe(false);
	});
});

describe('AnnouncementsPage', () => {
	let component: ReturnType<typeof mount> | null = null;
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(async () => {
		if (component) await unmount(component);
		component = null;
		vi.unstubAllGlobals();
	});

	function render(items: AdminAnnouncement[], readOnly = false) {
		const store = new AdminAnnouncementsStore();
		store.items = items;
		const save = vi.spyOn(store, 'save').mockResolvedValue(true);
		const remove = vi.spyOn(store, 'remove').mockResolvedValue(true);
		component = mount(AnnouncementsPageHarness, { target: document.body, props: { store, readOnly } });
		flushSync();
		return { store, save, remove };
	}
	function press(label: string): void {
		const button = [...document.querySelectorAll('button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent?.trim()) === label);
		if (!button) throw new Error(`no button ${label}`);
		button.click();
		flushSync();
	}
	function fill(selector: string, index: number, value: string): void {
		const field = document.querySelectorAll<HTMLInputElement>(selector)[index]!;
		field.value = value;
		field.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
	}
	function submit(): void {
		document.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		flushSync();
	}

	it('confirms before a maintenance locks users out, and turns it off at once', () => {
		const { save } = render([{ ...item, blocksAccess: true, enabled: false }]);
		press('Turn on: Upgrade');
		expect(save).not.toHaveBeenCalled();
		press('Start maintenance');
		expect(save).toHaveBeenCalledWith(expect.objectContaining({ enabled: true, blocksAccess: true }), 7);
	});

	it('ends a maintenance without a confirmation', () => {
		const { save } = render([{ ...item, blocksAccess: true }]);
		press('Turn off: Upgrade');
		expect(save).toHaveBeenCalledWith(expect.objectContaining({ enabled: false }), 7);
	});

	it('validates the form, then sends UTC dates', () => {
		const { save } = render([]);
		press('New announcement');
		submit();
		expect(document.body.textContent).toContain('Enter a message.');

		fill('form textarea', 0, ' Tonight ');
		fill('form input[type="text"]', 0, '01/02/2027, 20:00');
		fill('form input[type="text"]', 1, '01/02/2027, 19:00');
		submit();
		expect(document.body.textContent).toContain('The end must be after the start.');
		expect(save).not.toHaveBeenCalled();

		fill('form input[type="text"]', 1, '01/02/2027, 22:00');
		submit();
		expect(save).toHaveBeenCalledWith(
			expect.objectContaining({
				message: 'Tonight',
				startsAt: new Date(2027, 0, 2, 20).toISOString(),
				endsAt: new Date(2027, 0, 2, 22).toISOString()
			}),
			null
		);
	});

	it('confirms a deletion', () => {
		const { remove } = render([item]);
		press('Delete: Upgrade');
		expect(remove).not.toHaveBeenCalled();
		document.querySelector<HTMLButtonElement>('[data-testid="announcement-delete-confirm"]')?.click();
		press('Delete');
		expect(remove).toHaveBeenCalledWith(7);
	});

	it('offers auditors no action', () => {
		render([item], true);
		expect(document.querySelectorAll('button')).toHaveLength(0);
	});

	it('sends only the fields the API knows and reports a refusal', async () => {
		const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: 'invalid_announcement', message: 'message is required' }), { status: 400 }));
		vi.stubGlobal('fetch', fetchMock);
		const store = new AdminAnnouncementsStore();
		expect(await store.save(item, 7)).toBe(false);
		expect(store.saveError).toContain('message is required');

		const body = JSON.parse((fetchMock.mock.calls[0]![1] as RequestInit).body as string) as Record<string, unknown>;
		expect(Object.keys(body).sort()).toEqual(['blocksAccess', 'dismissible', 'enabled', 'endsAt', 'message', 'severity', 'showOnLogin', 'startsAt']);
	});
});
