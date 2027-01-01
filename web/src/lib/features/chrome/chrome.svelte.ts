import { getContext, setContext } from 'svelte';
import type { NotificationsState } from '#lib/features/notifications/notifications.svelte.js';

/**
 * ChromeState - owns the app-shell layout state: the sidebar drawer (open on
 * viewports < 900px, forced closed on desktop) and the command palette.
 *
 * Instantiated once in +layout.svelte and provided via
 * context, not a module singleton. The server is untouched by this feature.
 */
export class ChromeState {
	sidebarOpen = $state(false);

	openSidebar(): void {
		this.sidebarOpen = true;
	}

	closeSidebar(): void {
		this.sidebarOpen = false;
	}

	/** Desktop only: the sidebar is hidden and pages use the full width, remembered per browser. */
	sidebarCollapsed = $state(readFlag(SIDEBAR_STORAGE_KEY, 'collapsed'));

	toggleSidebarCollapsed(): void {
		this.sidebarCollapsed = !this.sidebarCollapsed;
		writeFlag(SIDEBAR_STORAGE_KEY, 'collapsed', this.sidebarCollapsed);
	}

	/** Command palette (ticket 06), opened by Cmd/Ctrl+K or a header button. */
	paletteOpen = $state(false);

	openPalette(): void {
		this.paletteOpen = true;
	}

	closePalette(): void {
		this.paletteOpen = false;
	}

	/** "Stop motion": freezes every animation app-wide (`html[data-motion-off]`), remembered per browser. */
	motionOff = $state(readFlag(MOTION_STORAGE_KEY, 'off'));

	toggleMotion(): void {
		this.motionOff = !this.motionOff;
		document.documentElement.toggleAttribute('data-motion-off', this.motionOff);
		writeFlag(MOTION_STORAGE_KEY, 'off', this.motionOff);
	}

	/** Pool users' notifications, owned by AppHeader (mounted on every viewport). */
	notifications = $state.raw<NotificationsState | null>(null);
}

/** Also read by the first-paint script in app.html. */
export const MOTION_STORAGE_KEY = 'pvmss-motion-v1';

export const SIDEBAR_STORAGE_KEY = 'pvmss-sidebar-v1';

function readFlag(key: string, value: string): boolean {
	try {
		return localStorage.getItem(key) === value;
	} catch {
		return false;
	}
}

function writeFlag(key: string, value: string, on: boolean): void {
	try {
		if (on) localStorage.setItem(key, value);
		else localStorage.removeItem(key);
	} catch {
		// Storage blocked: the choice still holds for this page view.
	}
}

const CHROME_CONTEXT_KEY = Symbol('chrome-layout');

export function setChromeContext(): ChromeState {
	const state = new ChromeState();
	setContext(CHROME_CONTEXT_KEY, state);
	return state;
}

export function getChromeContext(): ChromeState {
	return getContext<ChromeState>(CHROME_CONTEXT_KEY);
}
