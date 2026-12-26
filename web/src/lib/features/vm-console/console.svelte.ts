import { getContext, setContext } from 'svelte';
import RFB from '@novnc/novnc';
import { ApiRequestError } from '#lib/shared/api/client.js';
import { m } from '#lib/paraglide/messages.js';
import {
	buildConsoleWebSocketURL,
	consoleTicketErrorMessage,
	fetchConsoleTicket
} from './console';

/** Connection states the console UI reflects. */
export type ConsoleState = 'idle' | 'connecting' | 'connected' | 'disconnected' | 'error';

/** Clipboard direction for the paste-into-VM action. */
export type ClipboardState = {
	/** Text received from the remote VM via ServerCutText. */
	fromVM: string;
	/** Whether the remote server has clipboard capabilities. */
	serverHasClipboard: boolean;
};

/**
 * ConsoleStore - the Svelte 5 runes state for the VNC console. One instance
 * per console route. Owns the RFB
 * instance lifecycle: connect, disconnect, reconnect, scale, Ctrl+Alt+Del,
 * clipboard both ways.
 *
 * The store is deliberately thin - it wraps RFB's event-driven API in
 * $state fields the template can bind to, and nothing more. All the hard
 * parts (handshake, framebuffer decoding, input encoding) are noVNC's job.
 */
export class ConsoleStore {
	readonly cluster: string;
	readonly vmid: number;

	state = $state<ConsoleState>('idle');
	error = $state<string | null>(null);
	scaleViewport = $state(true);
	clipboard = $state<ClipboardState>({ fromVM: '', serverHasClipboard: false });


	#rfb: RFB | null = null;
	#container: HTMLElement | null = null;
	// Bumped by disconnect(); a connect() still awaiting its ticket sees the change and stops.
	#generation = 0;

	constructor(cluster: string, vmid: number) {
		this.cluster = cluster;
		this.vmid = vmid;
	}

	/** Attaches the RFB canvas to a target element and connects. */
	async connect(container: HTMLElement): Promise<void> {
		if (this.#rfb !== null || this.state === 'connecting' || this.state === 'connected') return;

		this.#container = container;
		this.state = 'connecting';
		this.error = null;
		const generation = this.#generation;

		let token: string;
		try {
			token = await fetchConsoleTicket(this.cluster, this.vmid);
		} catch (err) {
			if (generation !== this.#generation) return;
			this.state = 'error';
			this.error = consoleTicketErrorMessage(err, () => m['vms.console.errorTicket']());
			return;
		}
		if (generation !== this.#generation) return;

		const url = buildConsoleWebSocketURL(this.cluster, this.vmid, token);
		let rfb: RFB;
		try {
			rfb = new RFB(container, url, { shared: true });
		} catch {
			this.state = 'error';
			this.error = m['vms.console.errorConnection']();
			return;
		}

		this.#rfb = rfb;
		rfb.scaleViewport = this.scaleViewport;
		// Each listener ignores events from an RFB that has since been replaced or released.
		rfb.addEventListener('connect', () => {
			if (this.#owns(rfb)) this.#onConnect();
		});
		rfb.addEventListener('disconnect', (e) => {
			if (this.#owns(rfb)) this.#onDisconnect(e);
		});
		rfb.addEventListener('securityfailure', (e) => {
			if (this.#owns(rfb)) this.#onSecurityFailure(e);
		});
		rfb.addEventListener('clipboard', (e) => {
			if (this.#owns(rfb)) this.#onClipboard(e);
		});
		rfb.addEventListener('capabilities', (e) => {
			if (this.#owns(rfb)) this.#onCapabilities(e);
		});
	}

	/** Disconnects and releases the RFB instance. Safe to call when idle. */
	disconnect(): void {
		this.#generation += 1;
		const rfb = this.#rfb;
		if (rfb !== null) {
			this.#rfb = null;
			rfb.disconnect();
		}
		this.state = 'disconnected';
	}

	#owns(rfb: RFB): boolean {
		return this.#rfb === rfb;
	}

	/** Reconnects after a disconnect. Reuses the stored container. */
	async reconnect(): Promise<void> {
		this.disconnect();
		if (this.#container !== null) {
			await this.connect(this.#container);
		}
	}

	/** Toggles scale-to-fit and applies it to the live RFB instance. */
	toggleScale(): void {
		this.scaleViewport = !this.scaleViewport;
		if (this.#rfb !== null) {
			this.#rfb.scaleViewport = this.scaleViewport;
		}
	}

	/** Sends Ctrl+Alt+Del to the remote VM. No-op if not connected. */
	sendCtrlAltDel(): void {
		if (this.#rfb !== null && this.state === 'connected') {
			this.#rfb.sendCtrlAltDel();
		}
	}

	/** Moves the keyboard focus to the remote screen. No-op if not connected. */
	focus(): void {
		this.#rfb?.focus();
	}

	/** Sends one key to the remote VM. No-op if not connected. */
	sendKey(keysym: number, code: string, down: boolean): void {
		this.#rfb?.sendKey(keysym, code, down);
	}

	/** Pastes text from the local clipboard into the remote VM. */
	pasteToVM(text: string): void {
		if (this.#rfb !== null && this.state === 'connected' && text !== '') {
			this.#rfb.clipboardPasteFrom(text);
		}
	}

	/** Reads the local clipboard and pastes it into the remote VM. */
	async pasteFromLocalClipboard(): Promise<void> {
		if (navigator.clipboard === undefined) {
			this.error = m['vms.console.errorClipboardUnavailable']();
			return;
		}
		try {
			const text = await navigator.clipboard.readText();
			this.pasteToVM(text);
		} catch {
			this.error = m['vms.console.errorClipboardRead']();
		}
	}

	/** Copies the latest clipboard text received from the VM to the local clipboard. */
	async copyFromVMToLocal(): Promise<void> {
		if (this.clipboard.fromVM === '') return;
		if (navigator.clipboard === undefined) {
			this.error = m['vms.console.errorClipboardUnavailable']();
			return;
		}
		try {
			await navigator.clipboard.writeText(this.clipboard.fromVM);
		} catch {
			this.error = m['vms.console.errorClipboardWrite']();
		}
	}

	#onConnect(): void {
		this.state = 'connected';
		this.error = null;
	}

	#onDisconnect(e: Event): void {
		const detail = (e as CustomEvent<{ clean?: boolean }>).detail;
		this.state = 'disconnected';
		if (detail && typeof detail === 'object' && 'clean' in detail && !detail.clean) {
			this.error = m['vms.console.errorDisconnected']();
		}
		this.#rfb = null;
	}

	#onSecurityFailure(e: Event): void {
		const detail = (e as CustomEvent<{ reason?: string }>).detail;
		this.state = 'error';
		this.error = detail?.reason
			? m['vms.console.errorSecurityReason']({ reason: detail.reason })
			: m['vms.console.errorSecurity']();
	}

	#onClipboard(e: Event): void {
		const detail = (e as CustomEvent<{ text?: string }>).detail;
		if (detail && typeof detail === 'object' && 'text' in detail && typeof detail.text === 'string') {
			this.clipboard = { ...this.clipboard, fromVM: detail.text };
		}
	}

	#onCapabilities(e: Event): void {
		const detail = (e as CustomEvent<{ capabilities?: Record<string, boolean> }>).detail;
		if (detail && typeof detail === 'object' && 'capabilities' in detail) {
			const caps = detail.capabilities;
			this.clipboard = { ...this.clipboard, serverHasClipboard: caps?.clipboard ?? false };
		}
	}
}

const CONSOLE_CONTEXT_KEY = Symbol('vm-console');

/** Called once by the console route that owns this state. */
export function setConsoleContext(cluster: string, vmid: number): ConsoleStore {
	const store = new ConsoleStore(cluster, vmid);
	setContext(CONSOLE_CONTEXT_KEY, store);
	return store;
}

export function getConsoleContext(): ConsoleStore {
	return getContext<ConsoleStore>(CONSOLE_CONTEXT_KEY);
}

export { ApiRequestError };
