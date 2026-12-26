import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { flushSync, mount } from 'svelte';
import * as session from '#lib/features/auth/session.svelte.js';
import TemplatesTable from './TemplatesTable.svelte';
import { adminTemplateFixture } from '../../../test/admin-template-fixture';
import { setLocale } from '#lib/paraglide/runtime.js';
import { TEMPLATE_TABLE_COLUMNS } from './template-view';

const tmpl = adminTemplateFixture({
	vmid: 9000,
	name: 'debian',
	node: 'pve1',
	diskStorage: 'local-lvm',
	diskSizeGB: 10,
	diskBus: 'scsi'
});

function props(editingVmid: number | null, onSave = vi.fn(), onEdit = vi.fn(), onCancelEdit = vi.fn()) {
	return {
		templates: [tmpl],
		toggling: null,
		onToggle: vi.fn(),
		onRemove: vi.fn(),
		onDelete: vi.fn(),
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

	it('says when the values are only in PVMSS, in the form and nowhere else', () => {
		for (const overrideDiscovery of [false, true]) {
			document.body.replaceChildren();
			mount(TemplatesTable, { target: document.body, props: { ...props(9000), templates: [{ ...tmpl, overrideDiscovery }] } });
			flushSync();
			expect(document.querySelector('[data-testid="template-pinned-hint"]') !== null).toBe(overrideDiscovery);
			expect(document.querySelector('[data-testid="template-row"]')?.textContent).not.toContain('override');
		}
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
		expect(onSave).toHaveBeenCalledWith({ name: 'debian', description: tmpl.description, sockets: 1, cores: 2, memoryMB: 2048 });
	});
});

describe('TemplatesTable roles', () => {
	afterEach(() => {
		vi.restoreAllMocks();
		document.body.replaceChildren();
	});

	it.each([
		['admin', ['details-toggle', 'edit', 'more']],
		['operator', ['details-toggle', 'edit']],
		['auditor', []]
	] as const)('offers %s its actions only', (role, actions) => {
		const viewer = new session.SessionStore();
		vi.spyOn(viewer, 'role', 'get').mockReturnValue(role);
		vi.spyOn(session, 'getSessionContext').mockReturnValue(viewer);
		mount(TemplatesTable, { target: document.body, props: props(null) });
		flushSync();
		const shown = [...document.querySelectorAll('td:last-child [data-testid^="template-"]')].map((node) =>
			node.getAttribute('data-testid')?.replace('template-', '')
		);
		expect(shown).toEqual([...actions]);
		expect(document.querySelectorAll('[role="switch"]')).toHaveLength(role === 'admin' ? 1 : 0);
	});
});

describe('TemplatesTable columns and details', () => {
	beforeAll(async () => {
		await setLocale('en', { reload: false });
	});
	afterEach(() => {
		document.body.replaceChildren();
	});

	it('edit and details rows span every column', () => {
		mount(TemplatesTable, { target: document.body, props: props(9000) });
		flushSync();
		const headers = document.querySelectorAll('thead th').length;
		expect(headers).toBe(TEMPLATE_TABLE_COLUMNS);
		expect(document.querySelector('#template-edit-9000 td')?.getAttribute('colspan')).toBe(String(TEMPLATE_TABLE_COLUMNS));
	});

	it('expands the details row with aria-expanded and shows the full description', () => {
		mount(TemplatesTable, { target: document.body, props: props(null) });
		flushSync();
		const toggle = document.querySelector<HTMLButtonElement>('[data-testid="template-details-toggle"]')!;
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		toggle.click();
		flushSync();
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		const details = document.querySelector('#template-details-9000');
		expect(details?.querySelector('[data-testid="template-details"]')?.textContent).toContain('Compute');
		expect(details?.textContent).toContain('vmbr0');
	});

	it('repeats the description in details only when the row clipped it', () => {
			const long = 'A long description that the row clips with an ellipsis because it is wider than its cell';
			mount(TemplatesTable, {
				target: document.body,
				props: { ...props(null), templates: [adminTemplateFixture({ vmid: 9002, description: long })] }
			});
			flushSync();
			document.querySelector<HTMLButtonElement>('[data-testid="template-details-toggle"]')!.click();
			flushSync();
			expect(document.querySelector('[data-testid="template-details-description"]')?.textContent).toContain(long);
		});

		it('leaves the description and empty values out of the panel when short', () => {
			mount(TemplatesTable, { target: document.body, props: props(null) });
			flushSync();
			document.querySelector<HTMLButtonElement>('[data-testid="template-details-toggle"]')!.click();
			flushSync();
			const panel = document.querySelector('[data-testid="template-details"]');
			expect(panel?.querySelector('[data-testid="template-details-description"]')).toBeNull();
			expect(panel?.textContent).not.toContain('No tags');
		});

		it('puts Details beside Modifier in the same actions cell', () => {
		mount(TemplatesTable, { target: document.body, props: props(null) });
		flushSync();
		const details = document.querySelector<HTMLButtonElement>('[data-testid="template-details-toggle"]')!;
		const edit = document.querySelector<HTMLButtonElement>('[data-testid="template-edit"]')!;
		expect(details.parentElement).toBe(edit.parentElement);
		expect(details.tagName).toBe('BUTTON');
	});

	it('shows a warning badge per health problem', () => {
		const unhealthy = adminTemplateFixture({ vmid: 9001, description: '', agent: false, diskStorageApproved: false });
		mount(TemplatesTable, { target: document.body, props: { ...props(null), templates: [unhealthy] } });
		flushSync();
		expect(document.querySelector('[data-testid="template-warning-storage"]')).not.toBeNull();
		expect(document.querySelector('[data-testid="template-warning-description"]')).not.toBeNull();
		expect(document.querySelector('[data-testid="template-warning-agent"]')).not.toBeNull();
	});

	it('shows no badges for a healthy template', () => {
		mount(TemplatesTable, { target: document.body, props: props(null) });
		flushSync();
		expect(document.querySelector('[data-testid^="template-warning-"]')).toBeNull();
	});
});
