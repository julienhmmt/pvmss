import { afterEach, describe, expect, it, vi } from 'vitest';
import { clickCreateShortcut } from './create-shortcut';

function button(attrs: string): HTMLButtonElement {
	document.body.insertAdjacentHTML('beforeend', `<button ${attrs}>New</button>`);
	return document.body.lastElementChild as HTMLButtonElement;
}

describe('clickCreateShortcut', () => {
	afterEach(() => {
		document.body.replaceChildren();
	});

	it('clicks the marked create button', () => {
		const onClick = vi.fn();
		button('data-shortcut="new"').addEventListener('click', onClick);
		expect(clickCreateShortcut()).toBe(true);
		expect(onClick).toHaveBeenCalledOnce();
	});

	it('does nothing without a marked button, or when it is disabled', () => {
		expect(clickCreateShortcut()).toBe(false);
		button('data-shortcut="new" disabled');
		expect(clickCreateShortcut()).toBe(false);
	});

	it('does nothing while a dialog is open', () => {
		const onClick = vi.fn();
		button('data-shortcut="new"').addEventListener('click', onClick);
		document.body.insertAdjacentHTML('beforeend', '<dialog open></dialog>');
		expect(clickCreateShortcut()).toBe(false);
		expect(onClick).not.toHaveBeenCalled();
	});
});
