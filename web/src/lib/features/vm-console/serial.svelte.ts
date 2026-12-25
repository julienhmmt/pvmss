import { getContext, setContext } from 'svelte';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { ApiRequestError } from '#lib/shared/api/client.js';
import { m } from '#lib/paraglide/messages.js';
import { buildSerialWebSocketURL, consoleTicketErrorMessage, fetchSerialTicket } from './console';

const encoder = new TextEncoder();

/** Connection states the serial console UI reflects. Mirrors ConsoleState. */
export type SerialState = 'idle' | 'connecting' | 'connected' | 'disconnected' | 'error';

/**
 * SerialConsoleStore - the Svelte 5 runes state for the xterm.js serial
 * terminal. One instance per console route. Owns the xterm.js Terminal + FitAddon lifecycle and the raw
 * WebSocket byte tunnel to the backend's serial relay.
 *
 * The store is deliberately thin - it wraps xterm.js's API in $state fields the
 * template can bind to, and handles the Proxmox serial framing:
 *   - outgoing keystrokes: encoded as "0:len:data"
 *   - resize: sent as "1:cols:rows:"
 *   - keepalive: "2", sent every 30s
 *   - incoming output: raw terminal bytes, never framed
 * PVMSS's server is a dumb byte pipe; the framing lives here in the browser.
 */
export class SerialConsoleStore {
	readonly cluster: string;
	readonly vmid: number;

	state = $state<SerialState>('idle');
	error = $state<string | null>(null);

	#term: Terminal | null = null;
	#fit: FitAddon | null = null;
	#ws: WebSocket | null = null;
	#container: HTMLElement | null = null;
	#keepaliveTimer: ReturnType<typeof setInterval> | null = null;
	// connectedAt is set on WS open so we can detect an "instant close" - 
	// Proxmox returns EOF immediately when the VM has no serial device to
	// attach to (see #onClose).
	#connectedAt = 0;
	// Bumped by disconnect(); a connect() still awaiting its ticket sees the change and stops.
	#generation = 0;

	constructor(cluster: string, vmid: number) {
		this.cluster = cluster;
		this.vmid = vmid;
	}

	/** Attaches the xterm.js Terminal to a target element and connects. */
	async connect(container: HTMLElement): Promise<void> {
		if (this.#term !== null || this.state === 'connecting' || this.state === 'connected') return;

		this.#container = container;
		this.state = 'connecting';
		this.error = null;
		const generation = this.#generation;

		const term = new Terminal({
			cursorBlink: true,
			fontFamily: 'monospace',
			fontSize: 14,
			theme: { background: '#000000', foreground: '#e0e0e0' }
		});
		const fit = new FitAddon();
		term.loadAddon(fit);
		term.open(container);
		try {
			fit.fit();
		} catch {
			// fit can throw if the container has no dimensions yet; non-fatal
		}

		this.#term = term;
		this.#fit = fit;

		term.onData((data: string) => this.#sendInput(data));
		term.onResize(({ cols, rows }) => this.#sendResize(cols, rows));

		let token: string;
		try {
			token = await fetchSerialTicket(this.cluster, this.vmid);
		} catch (err) {
			if (generation !== this.#generation) return;
			this.state = 'error';
			this.error = consoleTicketErrorMessage(err, () => m['vms.console.errorTicket']());
			return;
		}
		// disconnect() already disposed this terminal; do not open a socket nobody owns.
		if (generation !== this.#generation) return;

		const url = buildSerialWebSocketURL(this.cluster, this.vmid, token);
		const ws = new WebSocket(url);
		ws.binaryType = 'arraybuffer';
		this.#ws = ws;

		// Each listener ignores events from a socket that has since been replaced or released.
		ws.addEventListener('open', () => {
			if (this.#owns(ws)) this.#onOpen();
		});
		ws.addEventListener('message', (e) => {
			if (this.#owns(ws)) this.#onMessage(e);
		});
		ws.addEventListener('close', () => {
			if (this.#owns(ws)) this.#onClose();
		});
		ws.addEventListener('error', () => {
			if (this.#owns(ws)) this.#onError();
		});
	}

	/** Disconnects and releases the xterm.js Terminal + WebSocket. Safe when idle. */
	disconnect(): void {
		this.#generation += 1;
		this.#stopKeepalive();
		this.#connectedAt = 0;
		if (this.#ws !== null) {
			this.#ws.close();
			this.#ws = null;
		}
		if (this.#term !== null) {
			this.#term.dispose();
			this.#term = null;
		}
		this.#fit = null;
		this.state = 'disconnected';
	}

	#owns(ws: WebSocket): boolean {
		return this.#ws === ws;
	}

	/** Reconnects after a disconnect. Reuses the stored container. */
	async reconnect(): Promise<void> {
		this.disconnect();
		if (this.#container !== null) {
			await this.connect(this.#container);
		}
	}

	/** Refits the terminal to its container. Called on mode switch / resize. */
	fit(): void {
		if (this.#fit !== null) {
			try {
				this.#fit.fit();
			} catch {
				// non-fatal
			}
		}
	}

	#onOpen(): void {
		this.state = 'connected';
		this.error = null;
		this.#connectedAt = Date.now();
		// Send initial resize so the remote knows our dimensions.
		if (this.#term !== null) {
			this.#sendResize(this.#term.cols, this.#term.rows);
		}
		// Proxmox expects periodic keepalive pings; send one every 30s.
		this.#startKeepalive();
	}

	/** Writes raw terminal output. xterm.js decodes the bytes itself, so a
	 *  character split across two messages survives. */
	#onMessage(event: MessageEvent): void {
		const data: unknown = event.data;
		if (data instanceof ArrayBuffer) this.#term?.write(new Uint8Array(data));
	}

	#onClose(): void {
		this.#stopKeepalive();
		this.#ws = null;

		// If the tunnel closed within ~2s of connecting and we received no
		// output, Proxmox most likely had nothing to attach to (no serial0 on
		// the VM). Surface a clear, actionable message instead of a silent
		// black screen. The user can still reconnect after fixing the VM.
		if (this.#connectedAt !== 0 && Date.now() - this.#connectedAt < 2000) {
			this.state = 'error';
			this.error = m['vms.console.serial.noSerial']();
			return;
		}

		this.state = 'disconnected';
	}

	#onError(): void {
		this.state = 'error';
		this.error = m['vms.console.connectionFailed']();
	}

	/** Encodes keystrokes as "0:len:data" (len in bytes) and sends to the server. */
	#sendInput(data: string): void {
		this.#send(`0:${encoder.encode(data).length}:${data}`);
	}

	/** Sends a resize frame "1:cols:rows:" to the server. */
	#sendResize(cols: number, rows: number): void {
		this.#send(`1:${cols}:${rows}:`);
	}

	/** The relay only accepts binary frames. */
	#send(frame: string): void {
		if (this.#ws === null || this.#ws.readyState !== WebSocket.OPEN) return;
		this.#ws.send(encoder.encode(frame));
	}

	#startKeepalive(): void {
		this.#stopKeepalive();
		this.#keepaliveTimer = setInterval(() => this.#send('2'), 30_000);
	}

	#stopKeepalive(): void {
		if (this.#keepaliveTimer !== null) {
			clearInterval(this.#keepaliveTimer);
			this.#keepaliveTimer = null;
		}
	}
}

const SERIAL_CONTEXT_KEY = Symbol('vm-serial-console');

/** Called once by the console route that owns this state. */
export function setSerialConsoleContext(cluster: string, vmid: number): SerialConsoleStore {
	const store = new SerialConsoleStore(cluster, vmid);
	setContext(SERIAL_CONTEXT_KEY, store);
	return store;
}

export function getSerialConsoleContext(): SerialConsoleStore {
	return getContext<SerialConsoleStore>(SERIAL_CONTEXT_KEY);
}

export { ApiRequestError };
