/**
 * Keyboard of the graphical console for machines whose guest starts with a US
 * layout, as cloud images do. Proxmox runs these with `keyboard: en-us`, so QEMU
 * turns each keysym into the key that carries it on a US keyboard.
 *
 * noVNC alone would send the character without the Shift it needs there: "1" on
 * AZERTY is typed with Shift, on QWERTY without. So this listens before noVNC
 * and sends the whole combination.
 */

/** `translate`: the guest is in QWERTY. `physical`: the guest has the user's layout. */
export type GuestKeyboard = 'translate' | 'physical';

/** Value of a VM's `keyboard` that turns this on. */
export const US_KEYBOARD = 'en-us';

export type SendKey = (keysym: number, code: string, down: boolean) => void;

const SHIFT = { keysym: 0xffe1, code: 'ShiftLeft' };
const CTRL = { keysym: 0xffe3, code: 'ControlLeft' };
const ALT = { keysym: 0xffe9, code: 'AltLeft' };

/** Printable keys of a US keyboard: code, character, character with Shift. */
const US_KEYS: ReadonlyArray<readonly [string, string, string]> = [
	['Backquote', '`', '~'],
	['Digit1', '1', '!'],
	['Digit2', '2', '@'],
	['Digit3', '3', '#'],
	['Digit4', '4', '$'],
	['Digit5', '5', '%'],
	['Digit6', '6', '^'],
	['Digit7', '7', '&'],
	['Digit8', '8', '*'],
	['Digit9', '9', '('],
	['Digit0', '0', ')'],
	['Minus', '-', '_'],
	['Equal', '=', '+'],
	['BracketLeft', '[', '{'],
	['BracketRight', ']', '}'],
	['Backslash', '\\', '|'],
	['Semicolon', ';', ':'],
	['Quote', "'", '"'],
	['Comma', ',', '<'],
	['Period', '.', '>'],
	['Slash', '/', '?'],
	['Space', ' ', ' '],
	...[...'abcdefghijklmnopqrstuvwxyz'].map((letter) => [`Key${letter.toUpperCase()}`, letter, letter.toUpperCase()] as const)
];

const CHARACTERS = new Map<string, { code: string; shift: boolean }>();
const KEYSYMS = new Map<string, number>();
for (const [code, plain, shifted] of US_KEYS) {
	CHARACTERS.set(shifted, { code, shift: true });
	CHARACTERS.set(plain, { code, shift: false });
	KEYSYMS.set(code, plain.charCodeAt(0));
}

/** Keys that type no character, by `KeyboardEvent.key`. */
const NAMED_KEYS = new Map<string, number>([
	['Backspace', 0xff08],
	['Tab', 0xff09],
	['Enter', 0xff0d],
	['Escape', 0xff1b],
	['Home', 0xff50],
	['ArrowLeft', 0xff51],
	['ArrowUp', 0xff52],
	['ArrowRight', 0xff53],
	['ArrowDown', 0xff54],
	['PageUp', 0xff55],
	['PageDown', 0xff56],
	['End', 0xff57],
	['Insert', 0xff63],
	['Delete', 0xffff],
	...Array.from({ length: 12 }, (_, index) => [`F${index + 1}`, 0xffbe + index] as const)
]);

/** Keys whose place does not depend on the layout, by `KeyboardEvent.code`. */
const PHYSICAL_KEYS = new Map<string, number>([
	...KEYSYMS,
	// The key next to the left Shift, absent from US keyboards. QEMU's en-us map
	// gives it "brokenbar" whatever the modifiers, unlike "less".
	['IntlBackslash', 0xa6],
	['ShiftLeft', SHIFT.keysym],
	['ShiftRight', 0xffe2],
	['ControlLeft', CTRL.keysym],
	['ControlRight', 0xffe4],
	['AltLeft', ALT.keysym],
	['AltRight', 0xffea],
	['NumpadEnter', 0xff8d],
	['NumpadMultiply', 0xffaa],
	['NumpadAdd', 0xffab],
	['NumpadSubtract', 0xffad],
	['NumpadDivide', 0xffaf]
]);

/**
 * Character of a dead key, which the browser reports without saying which one.
 * French and German keyboards: the user expects ^, ~ and ` to come out at once.
 */
function deadCharacter(event: KeyboardEvent, altGr: boolean): string | undefined {
	if (altGr) return { Digit2: '~', KeyN: '~', Digit7: '`' }[event.code];
	if (event.shiftKey) return event.code === 'Equal' ? '`' : undefined;
	return event.code === 'BracketLeft' || event.code === 'Backquote' ? '^' : undefined;
}

function isMac(): boolean {
	return /mac/i.test(navigator.userAgent);
}

/** Sends the characters the user types to a guest in QWERTY. */
function translator(send: SendKey): (event: KeyboardEvent) => void {
	let afterDeadKey = false;

	return (event) => {
		if (event.type !== 'keydown' || event.isComposing) return;
		if (['Shift', 'Control', 'Alt', 'AltGraph', 'CapsLock', 'NumLock'].includes(event.key)) return;

		// AltGr, or Option on a Mac, only served to type the character. Windows
		// reports AltGr as Ctrl+Alt too.
		const altGr = event.getModifierState('AltGraph') || (event.altKey && isMac());
		const wasAfterDeadKey = afterDeadKey;
		afterDeadKey = event.key === 'Dead';

		const modifiers: Array<{ keysym: number; code: string }> = [];
		if (event.ctrlKey && !(altGr && event.altKey && !isMac())) modifiers.push(CTRL);
		if (event.altKey && !altGr) modifiers.push(ALT);

		let keysym = NAMED_KEYS.get(event.key);
		let code = event.code;
		if (keysym !== undefined) {
			if (event.shiftKey) modifiers.push(SHIFT);
		} else {
			// The accent already went out: the space that completes it, or the accent
			// put on the next letter, must not be typed again.
			if (wasAfterDeadKey && event.code === 'Space') return;
			const typed = event.key === 'Dead' ? deadCharacter(event, altGr) : event.key;
			const character = wasAfterDeadKey ? typed?.normalize('NFD').charAt(0) : typed;
			const key = character === undefined ? undefined : CHARACTERS.get(character);
			if (character === undefined || key === undefined) return;
			if (key.shift) modifiers.push(SHIFT);
			keysym = character.charCodeAt(0);
			code = key.code;
		}

		for (const modifier of modifiers) send(modifier.keysym, modifier.code, true);
		send(keysym, code, true);
		send(keysym, code, false);
		for (const modifier of modifiers.reverse()) send(modifier.keysym, modifier.code, false);
	};
}

/** Sends the keys as they are placed, for a guest that has the user's layout. */
function forwarder(send: SendKey): { handle: (event: KeyboardEvent) => void; release: () => void } {
	const held = new Map<string, number>();

	function up(code: string): void {
		const keysym = held.get(code);
		if (keysym === undefined) return;
		held.delete(code);
		send(keysym, code, false);
	}

	return {
		handle(event) {
			if (event.type === 'keyup') {
				up(event.code);
				return;
			}
			// Windows sends a left Ctrl with AltGr.
			if (event.code === 'AltRight') up('ControlLeft');
			let keysym = NAMED_KEYS.get(event.key) ?? PHYSICAL_KEYS.get(event.code);
			if (keysym === undefined && event.code.startsWith('Numpad')) keysym = CHARACTERS.has(event.key) ? 0xff80 + event.key.charCodeAt(0) : undefined;
			if (keysym === undefined) return;
			// QEMU reads the state of Caps Lock from the case of letters.
			const upper = event.shiftKey !== event.getModifierState('CapsLock');
			if (event.code.startsWith('Key') && upper) keysym -= 0x20;
			held.set(event.code, keysym);
			send(keysym, event.code, true);
		},
		release() {
			for (const code of [...held.keys()]) up(code);
		}
	};
}

/** Takes over the keyboard of the console inside `container`. Returns the way to undo it. */
export function attachGuestKeyboard(container: HTMLElement, mode: GuestKeyboard, send: SendKey): () => void {
	const physical = mode === 'physical' ? forwarder(send) : null;
	const handle = physical?.handle ?? translator(send);
	const release = (): void => physical?.release();

	function listen(event: KeyboardEvent): void {
		event.stopPropagation();
		// Cmd and Windows shortcuts stay with the browser.
		if (event.metaKey) return;
		event.preventDefault();
		handle(event);
	}

	// Capture: noVNC listens on the canvas inside.
	container.addEventListener('keydown', listen, true);
	container.addEventListener('keyup', listen, true);
	window.addEventListener('blur', release);
	return () => {
		release();
		container.removeEventListener('keydown', listen, true);
		container.removeEventListener('keyup', listen, true);
		window.removeEventListener('blur', release);
	};
}

const storageKey = (cluster: string, vmid: number): string => `pvmss-console-keyboard-${cluster}-${vmid}`;

/** What the user last chose for this machine in this browser. */
export function readGuestKeyboard(cluster: string, vmid: number): GuestKeyboard {
	try {
		return localStorage.getItem(storageKey(cluster, vmid)) === 'physical' ? 'physical' : 'translate';
	} catch {
		return 'translate';
	}
}

export function saveGuestKeyboard(cluster: string, vmid: number, mode: GuestKeyboard): void {
	try {
		localStorage.setItem(storageKey(cluster, vmid), mode);
	} catch {
		// Storage may be blocked: the choice then lasts as long as the page.
	}
}
