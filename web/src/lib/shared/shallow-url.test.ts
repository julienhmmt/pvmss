import { beforeEach, describe, expect, it, vi } from 'vitest';

const nav = vi.hoisted(() => ({
	goto: vi.fn(() => Promise.resolve()),
	page: { url: new URL('http://localhost/admin/settings'), state: {}, shallow: null as { url: URL } | null }
}));
vi.mock('$app/navigation', () => ({ goto: nav.goto }));
vi.mock('$app/state', () => ({ page: nav.page }));

import { currentUrl, isUrlWrite, writeUrl } from './shallow-url';

describe('shallow-url', () => {
	beforeEach(() => {
		nav.goto.mockClear();
		nav.page.shallow = null;
	});

	it('reads the shallow URL before the last full navigation', () => {
		expect(currentUrl().search).toBe('');
		nav.page.shallow = { url: new URL('http://localhost/admin/settings?tab=logging') };
		expect(currentUrl().search).toBe('?tab=logging');
	});

	it('writes the URL without a navigation, pushing by default', () => {
		const url = new URL('http://localhost/admin/settings?tab=logging');
		writeUrl(url);
		expect(nav.goto).toHaveBeenLastCalledWith('/admin/settings?tab=logging', { state: {}, shallow: true, replace: false });
		writeUrl(url, { replace: true });
		expect(nav.goto).toHaveBeenLastCalledWith('/admin/settings?tab=logging', { state: {}, shallow: true, replace: true });
	});

	it('tells a URL write from real navigations', () => {
		expect(isUrlWrite({ type: 'goto', shallow: true })).toBe(true);
		expect(isUrlWrite({ type: 'popstate', shallow: true })).toBe(false);
		expect(isUrlWrite({ type: 'goto', shallow: false })).toBe(false);
	});
});
