import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ChromeState, SIDEBAR_STORAGE_KEY } from './chrome.svelte';

function stubViewport(width: number): void {
	vi.stubGlobal('matchMedia', (query: string) => ({
		matches: query.includes('max-width') ? width <= 900 : width >= 900,
		media: query,
		onchange: null,
		addEventListener: vi.fn(),
		removeEventListener: vi.fn(),
		addListener: vi.fn(),
		removeListener: vi.fn(),
		dispatchEvent: vi.fn()
	}));
}

describe('ChromeState', () => {
	beforeEach(() => {
		stubViewport(1200);
	});

	it('drawer is closed by default', () => {
		const state = new ChromeState();
		expect(state.sidebarOpen).toBe(false);
	});

	it('openSidebar / closeSidebar flip the drawer', () => {
		const state = new ChromeState();
		state.openSidebar();
		expect(state.sidebarOpen).toBe(true);
		state.closeSidebar();
		expect(state.sidebarOpen).toBe(false);
	});

	it('closeSidebar forces the drawer closed', () => {
		const state = new ChromeState();
		state.openSidebar();
		expect(state.sidebarOpen).toBe(true);
		state.closeSidebar();
		expect(state.sidebarOpen).toBe(false);
	});
});

describe('ChromeState sidebar collapse', () => {
	it('toggles and is remembered', () => {
		localStorage.clear();
		const state = new ChromeState();
		expect(state.sidebarCollapsed).toBe(false);
		state.toggleSidebarCollapsed();
		expect(new ChromeState().sidebarCollapsed).toBe(true);
		state.toggleSidebarCollapsed();
		expect(localStorage.getItem(SIDEBAR_STORAGE_KEY)).toBeNull();
	});
});
