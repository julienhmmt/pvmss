import { flushSync, mount, unmount } from 'svelte';
import { afterEach, describe, expect, it } from 'vitest';
import HomeCapabilities from './HomeCapabilities.svelte';

describe('HomeCapabilities', () => {
	afterEach(() => document.documentElement.removeAttribute('data-motion-off'));

	it('brings the whole rack online without an update loop when motion is stopped', () => {
		document.documentElement.setAttribute('data-motion-off', '');
		const target = document.body.appendChild(document.createElement('div'));
		const component = mount(HomeCapabilities, { target });
		expect(() => flushSync()).not.toThrow();
		const count = target.querySelectorAll('.pv-blade').length;
		expect(target.textContent).toContain(`${count}/${count}`);
		void unmount(component);
		target.remove();
	});
});
