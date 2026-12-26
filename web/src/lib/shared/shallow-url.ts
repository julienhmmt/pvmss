import { goto, type AfterNavigate, type OnNavigate } from '$app/navigation';
import { page } from '$app/state';

/**
 * The URL in the address bar. SvelteKit keeps `page.url` on the last full
 * navigation, so a query string written by `writeUrl` is only in `page.shallow`.
 */
export function currentUrl(): typeof page.url {
	return page.shallow?.url ?? page.url;
}

/** Shows `url` in the address bar without a navigation. Pushes a history entry unless `replace`. */
export function writeUrl(url: URL, options: { replace?: boolean } = {}): void {
	void goto(`${url.pathname}${url.search}`, { state: page.state, shallow: true, replace: options.replace ?? false });
}

/**
 * True when navigation hooks run only because `writeUrl` changed the URL.
 * Going back to such an entry also has `shallow` set but is a real navigation.
 */
export function isUrlWrite(navigation: Pick<AfterNavigate | OnNavigate, 'type' | 'shallow'>): boolean {
	return navigation.shallow && navigation.type === 'goto';
}
