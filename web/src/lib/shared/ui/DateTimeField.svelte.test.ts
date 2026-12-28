import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { overwriteGetLocale } from '#lib/paraglide/runtime.js';
import DateTimeField from './DateTimeField.svelte';

const popup = (): HTMLElement | null => document.querySelector<HTMLElement>('[role="dialog"]');
const input = (): HTMLInputElement => document.querySelector<HTMLInputElement>('input')!;
const button = (label: string): HTMLButtonElement => {
	const found = [...document.querySelectorAll('button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent?.trim()) === label);
	if (!found) throw new Error(`no button "${label}"`);
	return found;
};
const press = (label: string): void => {
	button(label).click();
	flushSync();
};
const key = (name: string): KeyboardEvent => {
	const event = new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true });
	document.activeElement!.dispatchEvent(event);
	flushSync();
	return event;
};

describe('DateTimeField', () => {
	let mounted: Record<string, unknown>;

	function render(value = '', fallback: Date | null = null): void {
		mounted = mount(DateTimeField, { target: document.body.appendChild(document.createElement('div')), props: { id: 'start', label: 'Start', value, fallback } });
		flushSync();
		press('Choose date and time: Start');
	}

	beforeEach(() => {
		overwriteGetLocale(() => 'en');
		vi.useFakeTimers({ toFake: ['Date'] });
		vi.setSystemTime(new Date(2027, 0, 15, 9, 20));
	});

	afterEach(async () => {
		await unmount(mounted);
		vi.useRealTimers();
		document.body.innerHTML = '';
	});

	it('fills the field from the calendar, then the time', () => {
		render();
		expect(document.querySelector('[aria-current="date"]')?.textContent?.trim()).toBe('15');
		press('Next month');
		press('Tuesday, February 2, 2027');
		expect(input().value).toBe('02/02/2027, 10:00');
		press('Hour 20');
		press('Minute 45');
		expect(input().value).toBe('02/02/2027, 20:45');
		expect(document.querySelector('[aria-selected="true"]')?.textContent?.trim()).toBe('2');
		press('Done');
		expect(popup()).toBeNull();
		expect(document.activeElement).toBe(button('Choose date and time: Start'));
	});

	it('opens on the typed value and keeps its exact minute', () => {
		render('03/10/2027, 08:07');
		expect(document.activeElement?.getAttribute('aria-label')).toBe('Wednesday, March 10, 2027');
		press('Thursday, March 11, 2027');
		expect(input().value).toBe('03/11/2027, 08:07');
	});

	it('opens an empty field where the caller asks, without choosing for the user', () => {
		render('', new Date(2027, 4, 3, 22));
		expect(input().value).toBe('');
		expect(document.querySelector('[aria-selected="true"]')).toBeNull();
		press('Hour 23');
		expect(input().value).toBe('05/03/2027, 23:00');
	});

	it('clears the field', () => {
		render('03/10/2027, 08:07');
		press('Clear');
		expect(input().value).toBe('');
		expect(popup()).toBeNull();
	});

	it('moves with the arrow keys, across months', async () => {
		render('01/31/2027, 08:00');
		key('ArrowRight');
		await tick();
		expect(document.activeElement?.getAttribute('aria-label')).toBe('Monday, February 1, 2027');
		key('PageDown');
		await tick();
		expect(document.activeElement?.getAttribute('aria-label')).toBe('Monday, March 1, 2027');
		expect(input().value).toBe('01/31/2027, 08:00');

		button('Hour 08').focus();
		key('ArrowLeft');
		await tick();
		expect(input().value).toBe('01/31/2027, 07:00');
		expect(document.activeElement).toBe(button('Hour 07'));
		key('ArrowDown');
		await tick();
		expect(input().value).toBe('01/31/2027, 13:00');
	});

	it('Escape closes the popup without reaching the dialog around it', () => {
		const outer = vi.fn();
		document.body.addEventListener('keydown', outer);
		render();
		expect(key('Escape').defaultPrevented).toBe(true);
		expect(popup()).toBeNull();
		expect(outer).not.toHaveBeenCalled();
		key('Escape');
		expect(outer).toHaveBeenCalledOnce();
		document.body.removeEventListener('keydown', outer);
	});

	it('stays open when Safari moves the focus to a container, closes when it really leaves', () => {
		render();
		const leave = (relatedTarget: Element): void => {
			document.activeElement!.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget }));
			flushSync();
		};
		leave(document.body);
		expect(popup()).not.toBeNull();
		leave(document.body.appendChild(document.createElement('button')));
		expect(popup()).toBeNull();
	});

	it('closes on a press outside, not inside', () => {
		render();
		popup()!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
		flushSync();
		expect(popup()).not.toBeNull();
		document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
		flushSync();
		expect(popup()).toBeNull();
	});
});
