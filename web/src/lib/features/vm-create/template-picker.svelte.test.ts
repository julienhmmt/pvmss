import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount, unmount } from 'svelte';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import TemplatePicker from './TemplatePicker.svelte';

const templates: object[] = [];
vi.mock('./create.svelte', () => ({ getVmCreateContext: () => ({ templateId: 0, catalog: { templates } }) }));

let component: ReturnType<typeof mount> | undefined;
afterEach(async () => {
	if (component) await unmount(component);
	document.body.innerHTML = '';
});

function groups(): [string, string[]][] {
	return [...document.querySelectorAll('optgroup')].map((group) => [
		group.label,
		[...group.querySelectorAll('option')].map((option) => option.textContent)
	]);
}

describe('TemplatePicker', () => {
	it('lists cloud images apart, and names the node when there are several', () => {
		void setLocale('en', { reload: false });
		templates.push(
			{ vmid: 1, node: 'pve1', name: 'windows', diskSizeGB: 60 },
			{ vmid: 2, node: 'pve2', name: 'ubuntu', diskSizeGB: 10, cloudInitCapable: true },
			{ vmid: 3, node: 'pve1', name: 'debian', diskSizeGB: 10, cloudInitCapable: true }
		);
		component = mount(TemplatePicker, { target: document.body });
		expect(groups()).toEqual([
			[m['vms.create.templateGroup.cloud'](), ['debian · 10 GB · pve1', 'ubuntu · 10 GB · pve2']],
			[m['vms.create.templateGroup.other'](), ['windows · 60 GB · pve1']]
		]);
	});
});
