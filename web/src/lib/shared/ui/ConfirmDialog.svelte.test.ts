import { afterEach, describe, it, expect } from 'vitest';
import { mount, flushSync } from 'svelte';
import ConfirmDialog from './ConfirmDialog.svelte';

const base = {
	open: true,
	title: 'T',
	message: 'M',
	confirmLabel: 'OK',
	cancelLabel: 'Cancel',
	testId: 'confirm',
	onConfirm: () => {},
	onClose: () => {}
};

function confirmButton(): HTMLElement {
	const el = document.querySelector<HTMLElement>('[data-testid="confirm"]');
	if (!el) throw new Error('confirm button not rendered');
	return el;
}

describe('ConfirmDialog', () => {
	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('uses a destructive confirm button by default', () => {
		mount(ConfirmDialog, { target: document.body, props: base });
		flushSync();
		expect(confirmButton().className).toContain('bg-destructive');
	});

	it('uses a primary confirm button when tone is primary', () => {
		mount(ConfirmDialog, { target: document.body, props: { ...base, tone: 'primary' } });
		flushSync();
		expect(confirmButton().className).toContain('bg-primary-solid');
		expect(confirmButton().className).not.toContain('bg-destructive');
	});
});

describe('ConfirmDialog typed confirm', () => {
	afterEach(() => {
		document.body.innerHTML = '';
	});

	it('keeps confirm disabled until the exact text is typed', () => {
		mount(ConfirmDialog, { target: document.body, props: { ...base, confirmText: 'prod' } });
		flushSync();
		const input = document.querySelector<HTMLInputElement>('[data-testid="confirm-input"]');
		if (!input) throw new Error('typed-confirm input not rendered');
		expect(confirmButton().hasAttribute('disabled')).toBe(true);
		input.value = 'pro';
		input.dispatchEvent(new Event('input'));
		flushSync();
		expect(confirmButton().hasAttribute('disabled')).toBe(true);
		input.value = 'prod';
		input.dispatchEvent(new Event('input'));
		flushSync();
		expect(confirmButton().hasAttribute('disabled')).toBe(false);
	});

	it('renders the confirm text in a mono code element inside the label', () => {
		mount(ConfirmDialog, { target: document.body, props: { ...base, confirmText: 'prod' } });
		flushSync();
		const label = document.querySelector<HTMLLabelElement>('label[for="confirm-dialog-typed"]');
		const code = label?.querySelector('code');
		expect(code?.textContent).toBe('prod');
		expect(code?.className).toContain('font-mono');
		expect(label?.textContent).toContain('prod');
		expect(label?.textContent).not.toContain('@@name@@');
	});
});
