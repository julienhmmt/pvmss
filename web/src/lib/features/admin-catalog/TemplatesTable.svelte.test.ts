import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { flushSync, mount } from 'svelte';
import TemplatesTable from './TemplatesTable.svelte';
import type { AdminTemplate } from './admin-catalog.svelte';
import { setLocale } from '#lib/paraglide/runtime.js';

const tmpl = {
	vmid: 9000,
	name: 'debian',
	node: 'pve1',
	diskStorage: 'local-lvm',
	diskSizeGB: 10,
	diskBus: 'scsi',
	enabled: true,
	missing: false,
	diskUnreadable: false,
	overrideDiscovery: false
} as AdminTemplate;

function props(editingVmid: number | null, onSave = vi.fn(), onEdit = vi.fn(), onCancelEdit = vi.fn()) {
	return {
		templates: [tmpl],
		toggling: null,
		onToggle: vi.fn(),
		onRemove: vi.fn(),
		onEdit,
		editingVmid,
		saving: false,
		onSave,
		onCancelEdit,
		sortBy: 'vmid' as const,
		sortDir: 'asc' as const,
		onSort: vi.fn()
	};
}

describe('TemplatesTable inline edit', () => {
	beforeAll(async () => {
		await setLocale('en', { reload: false });
	});
	afterEach(() => {
		document.body.replaceChildren();
	});

	it('expands the edit form under the row instead of a dialog', () => {
		mount(TemplatesTable, { target: document.body, props: props(9000) });
		flushSync();
		const row = document.getElementById('template-edit-9000');
		expect(row?.tagName).toBe('TR');
		expect(row?.querySelector('form')).not.toBeNull();
		expect(document.querySelector('dialog')).toBeNull();
		expect(document.querySelector('[data-testid="template-edit"]')?.getAttribute('aria-expanded')).toBe('true');
	});

	it('toggles: Edit opens, Edit again cancels', () => {
		const onEdit = vi.fn();
		const onCancelEdit = vi.fn();
		mount(TemplatesTable, { target: document.body, props: props(null, vi.fn(), onEdit, onCancelEdit) });
		flushSync();
		expect(document.getElementById('template-edit-9000')).toBeNull();
		document.querySelector<HTMLButtonElement>('[data-testid="template-edit"]')!.click();
		expect(onEdit).toHaveBeenCalledWith(tmpl);
	});

	it('submits the patch', () => {
		const onSave = vi.fn();
		mount(TemplatesTable, { target: document.body, props: props(9000, onSave) });
		flushSync();
		document.querySelector<HTMLFormElement>('#template-edit-9000 form')!.requestSubmit();
		expect(onSave).toHaveBeenCalledWith(expect.objectContaining({ node: 'pve1', diskSizeGB: 10 }));
	});
});
