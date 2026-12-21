import { describe, it, expect, beforeAll, afterEach } from 'vitest';
import { mount } from 'svelte';
import OsMark from './OsMark.svelte';
import { setLocale } from '#lib/paraglide/runtime.js';

function logoFor(ostype: string, size?: 'sm' | 'lg'): Element {
	document.body.innerHTML = '';
	mount(OsMark, {
		target: document.body,
		props: size === undefined ? { ostype } : { ostype, size }
	});
	const logo = document.body.querySelector('svg');
	if (logo === null) throw new Error('OsMark rendered no logo');
	return logo;
}

describe('OsMark', () => {
	beforeAll(() => setLocale('en', { reload: false }));
	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('draws a different logo per family', () => {
		const linux = logoFor('l26').innerHTML;
		const windows = logoFor('win11').innerHTML;
		const other = logoFor('').innerHTML;
		expect(new Set([linux, windows, other]).size).toBe(3);
	});

	it('mutes the neutral glyph for an unknown family', () => {
		expect(logoFor('solaris').getAttribute('class')).toContain('text-muted-foreground');
		expect(logoFor('l26').getAttribute('class')).not.toContain('text-muted-foreground');
	});

	it('applies the small size by default and the large one on request', () => {
		expect(logoFor('l26').getAttribute('class')).toContain('h-5');
		expect(logoFor('l26', 'lg').getAttribute('class')).toContain('h-7');
	});

	it('names the OS family for assistive tech', () => {
		expect(logoFor('l26').getAttribute('aria-label')).toBe('Linux');
		expect(logoFor('win11').getAttribute('aria-label')).toBe('Windows');
		expect(logoFor('').getAttribute('aria-label')).toBe('Unknown OS');
	});
});
