import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { attachGuestKeyboard, readGuestKeyboard, saveGuestKeyboard, type GuestKeyboard } from './keyboard';

const NAMES: Record<number, string> = { 0xffe1: 'Shift', 0xffe3: 'Ctrl', 0xffe9: 'Alt', 0xffea: 'AltGr', 0xff0d: 'Enter' };

let container: HTMLElement;
let canvas: HTMLElement;
let sent: string[];
let detach: () => void;

beforeEach(() => {
	container = document.createElement('div');
	canvas = document.createElement('canvas');
	container.append(canvas);
	sent = [];
});

afterEach(() => {
	detach();
	vi.unstubAllGlobals();
});

function attach(mode: GuestKeyboard): void {
	detach = attachGuestKeyboard(container, mode, (keysym, _code, down) => {
		sent.push(`${down ? '+' : '-'}${NAMES[keysym] ?? String.fromCharCode(keysym)}`);
	});
}

function press(key: string, code: string, init: KeyboardEventInit = {}, type = 'keydown'): KeyboardEvent {
	const event = new KeyboardEvent(type, { key, code, bubbles: true, cancelable: true, ...init });
	// The test DOM does not read these two from the init.
	event.getModifierState = (name) => (name === 'AltGraph' && init.modifierAltGraph === true) || (name === 'CapsLock' && init.modifierCapsLock === true);
	canvas.dispatchEvent(event);
	return event;
}

describe('translate', () => {
	beforeEach(() => attach('translate'));

	it.each([
		['a letter that moves', 'a', 'KeyQ', {}, ['+a', '-a']],
		['an upper-case letter', 'A', 'KeyQ', { shiftKey: true }, ['+Shift', '+A', '-A', '-Shift']],
		['a digit typed with Shift on AZERTY', '1', 'Digit1', { shiftKey: true }, ['+1', '-1']],
		['a symbol typed without Shift on AZERTY', '&', 'Digit1', {}, ['+Shift', '+&', '-&', '-Shift']],
		['AltGr on Linux', '@', 'Digit0', { modifierAltGraph: true }, ['+Shift', '+@', '-@', '-Shift']],
		['AltGr on Windows', '|', 'Digit6', { modifierAltGraph: true, ctrlKey: true, altKey: true }, ['+Shift', '+|', '-|', '-Shift']],
		['the circumflex dead key', 'Dead', 'BracketLeft', {}, ['+Shift', '+^', '-^', '-Shift']],
		['the tilde dead key', 'Dead', 'Digit2', { modifierAltGraph: true }, ['+Shift', '+~', '-~', '-Shift']],
		['Ctrl+C', 'c', 'KeyC', { ctrlKey: true }, ['+Ctrl', '+c', '-c', '-Ctrl']],
		['Shift+Enter', 'Enter', 'Enter', { shiftKey: true }, ['+Shift', '+Enter', '-Enter', '-Shift']],
		['a letter absent from US keyboards', 'é', 'Digit2', {}, []],
		['a modifier alone', 'Shift', 'ShiftLeft', { shiftKey: true }, []]
	])('sends %s', (_name, key, code, init, expected) => {
		press(key, code, init);
		expect(sent).toEqual(expected);
	});

	it('types a dead key once when a space or a letter follows', () => {
		press('Dead', 'BracketLeft');
		press('^', 'Space');
		press('Dead', 'BracketLeft');
		press('ê', 'KeyE');
		expect(sent.filter((key) => key.startsWith('+') && key !== '+Shift')).toEqual(['+^', '+^', '+e']);
	});

	it('reads Option as part of the character on a Mac', () => {
		vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)' });
		press('|', 'KeyL', { altKey: true, shiftKey: true });
		expect(sent).toEqual(['+Shift', '+|', '-|', '-Shift']);
	});

	it('hides keys from noVNC, and leaves Cmd shortcuts to the browser', () => {
		const novnc = vi.fn();
		canvas.addEventListener('keydown', novnc);
		expect(press('a', 'KeyQ').defaultPrevented).toBe(true);
		expect(press('r', 'KeyR', { metaKey: true }).defaultPrevented).toBe(false);
		expect(novnc).not.toHaveBeenCalled();
		expect(sent).toEqual(['+a', '-a']);
	});
});

describe('physical', () => {
	beforeEach(() => attach('physical'));

	it('sends the place of the key, held until it is released', () => {
		press('a', 'KeyQ');
		press('a', 'KeyQ', {}, 'keyup');
		expect(sent).toEqual(['+q', '-q']);
	});

	it('keeps AltGr alone when Windows adds Ctrl', () => {
		press('Control', 'ControlLeft', { ctrlKey: true });
		press('AltGraph', 'AltRight', { ctrlKey: true, altKey: true });
		press('@', 'Digit0', { ctrlKey: true, altKey: true });
		expect(sent).toEqual(['+Ctrl', '-Ctrl', '+AltGr', '+0']);
	});

	it('matches the case of letters to Shift and Caps Lock', () => {
		press('A', 'KeyQ', { shiftKey: true });
		press('A', 'KeyQ', { modifierCapsLock: true });
		press('a', 'KeyQ', { modifierCapsLock: true, shiftKey: true });
		expect(sent).toEqual(['+Q', '+Q', '+q']);
	});

	it('sends numeric pad digits as such', () => {
		press('7', 'Numpad7');
		expect(sent).toEqual([`+${String.fromCharCode(0xffb7)}`]);
	});

	it('releases held keys when the window loses focus', () => {
		press('Shift', 'ShiftLeft', { shiftKey: true });
		window.dispatchEvent(new Event('blur'));
		expect(sent).toEqual(['+Shift', '-Shift']);
	});
});

it('remembers the choice for each machine', () => {
	saveGuestKeyboard('default', 100, 'physical');
	expect(readGuestKeyboard('default', 100)).toBe('physical');
	expect(readGuestKeyboard('default', 101)).toBe('translate');
	localStorage.clear();
});
