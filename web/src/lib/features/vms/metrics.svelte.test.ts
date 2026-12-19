import { getLocale, setLocale } from '#lib/paraglide/runtime.js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MetricsStore } from './metrics.svelte';

type StubEventSource = EventSource & {
	url: string;
	closed: boolean;
};

class FakeEventSource {
	url: string;
	closed = false;
	onopen: ((this: EventSource, ev: Event) => void) | null = null;
	onmessage: ((this: EventSource, ev: MessageEvent) => void) | null = null;
	onerror: ((this: EventSource, ev: Event) => void) | null = null;

	constructor(url: string) {
		this.url = url;
	}

	close() {
		this.closed = true;
	}
}

let lastSource: StubEventSource | null = null;

function makeEventSourceConstructor() {
	return function (this: unknown, url: string) {
		lastSource = new FakeEventSource(url) as unknown as StubEventSource;
		return lastSource;
	} as unknown as typeof EventSource;
}

const tick = (timestamp: string): MessageEvent =>
	new MessageEvent('message', {
		data: JSON.stringify({
			timestamp,
			cpuPercent: 42,
			memoryUsedBytes: 1,
			memoryMaxBytes: 2,
			diskReadBytesPerSec: 3,
			diskWriteBytesPerSec: 4,
			netInBytesPerSec: 5,
			netOutBytesPerSec: 6
		})
	});

describe('MetricsStore', () => {
	beforeEach(() => {
		lastSource = null;
		vi.stubGlobal('EventSource', makeEventSourceConstructor());
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.useRealTimers();
		lastSource = null;
	});

	it('localizes network and malformed stream errors', async ({ onTestFinished }) => {
		const previous = getLocale();
		onTestFinished(() => setLocale(previous, { reload: false }));
		await setLocale('fr', { reload: false });
		vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
		const store = new MetricsStore('default', 100, () => true);

		await store.loadHistory();
		expect(store.error).toBe('Impossible de charger l’historique des métriques.');

		store.connect();
		lastSource!.onmessage?.(new MessageEvent('message', { data: '{}' }));
		expect(store.streamError).toBe('Les données de mesure reçues sont invalides.');
		store.disconnect();
	});

	it('does not connect when the VM is not running', () => {
		const store = new MetricsStore('default', 100, () => false);
		store.connect();

		expect(lastSource).toBeNull();
		expect(store.streamState).toBe('idle');
	});

	it('opens an EventSource to the metrics stream when running', () => {
		const store = new MetricsStore('default', 100, () => true);
		store.connect();

		expect(store.streamState).toBe('connecting');
		expect(lastSource).not.toBeNull();
		expect(lastSource!.url).toBe('/api/v1/vms/default/100/metrics/stream');

		lastSource!.onopen?.(new Event('open'));
		expect(store.streamState).toBe('connected');
	});

	it('merges live ticks into the samples list', () => {
		const store = new MetricsStore('default', 100, () => true);
		store.connect();

		lastSource!.onmessage?.(
			new MessageEvent('message', {
				data: JSON.stringify({
					timestamp: '2026-01-01T00:00:00Z',
					cpuPercent: 42,
					memoryUsedBytes: 1,
					memoryMaxBytes: 2,
					diskReadBytesPerSec: 3,
					diskWriteBytesPerSec: 4,
					netInBytesPerSec: 5,
					netOutBytesPerSec: 6
				})
			})
		);

		expect(store.samples.length).toBe(1);
		expect(store.samples[0]?.cpuPercent).toBe(42);
	});

	it('keeps live ticks off the day range', async () => {
		vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')));
		const store = new MetricsStore('default', 100, () => true);
		store.connect();
		lastSource!.onmessage?.(tick('2026-01-01T00:00:00Z'));

		await store.setRange('day');

		expect(store.samples.length).toBe(0);
		store.disconnect();
	});

	it('refreshes the history every minute while connected, without a loading state', () => {
		vi.useFakeTimers();
		const fetcher = vi.fn().mockReturnValue(new Promise(() => {}));
		vi.stubGlobal('fetch', fetcher);
		const store = new MetricsStore('default', 100, () => true);
		store.connect();

		vi.advanceTimersByTime(60_000);
		expect(fetcher).toHaveBeenCalledTimes(1);
		expect(store.loading).toBe(false);

		store.disconnect();
		vi.advanceTimersByTime(60_000);
		expect(fetcher).toHaveBeenCalledTimes(1);
	});

	it('closes the EventSource on disconnect', () => {
		const store = new MetricsStore('default', 100, () => true);
		store.connect();
		store.disconnect();

		expect(lastSource?.closed).toBe(true);
		expect(store.streamState).toBe('idle');
	});

	it('does not open a second EventSource if already connected', () => {
		const store = new MetricsStore('default', 100, () => true);
		store.connect();
		const first = lastSource;
		store.connect();

		expect(lastSource).toBe(first);
	});

	it('triggers reconnect state on EventSource error', () => {
		vi.useFakeTimers();
		const store = new MetricsStore('default', 100, () => true);
		store.connect();

		lastSource!.onerror?.(new Event('error'));

		expect(store.streamState).toBe('reconnecting');
	});
});
