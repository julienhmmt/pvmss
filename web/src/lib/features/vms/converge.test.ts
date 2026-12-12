import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { convergeSingle, convergeBatch, ACTION_POLL_MS, ACTION_CONVERGE_TIMEOUT_MS } from './converge';

vi.mock('#lib/shared/api/client.js', () => ({
	get: vi.fn(),
	post: vi.fn(),
}));

// Import after mock so the mock is in effect.
const { get, post } = await import('#lib/shared/api/client.js');

function mockGet(status: string): void {
	vi.mocked(get).mockResolvedValueOnce({ status, uptime: 0 });
}

function mockPost(results: Array<{ cluster: string; vmid: number; status: string }>): void {
	vi.mocked(post).mockResolvedValueOnce(results);
}

function mockGetError(): void {
	vi.mocked(get).mockRejectedValueOnce(new Error('network error'));
}

function mockPostError(): void {
	vi.mocked(post).mockRejectedValueOnce(new Error('network error'));
}

describe('convergeSingle', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.mocked(get).mockReset();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('converges on the first tick when status matches', async () => {
		mockGet('running');
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
		);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenCalledWith('running', undefined);
		expect(get).toHaveBeenCalledTimes(1);
	});

	it('converges after several polls', async () => {
		mockGet('stopped');
		mockGet('stopped');
		mockGet('running');
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenLastCalledWith('running', undefined);
		expect(get).toHaveBeenCalledTimes(3);
	});

	it('expires gracefully after the timeout, accepting the last reading', async () => {
		vi.mocked(get).mockResolvedValue({ status: 'stopped', uptime: 0 });
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_CONVERGE_TIMEOUT_MS + ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(false));

		expect(onTick).toHaveBeenLastCalledWith('stopped', undefined);
	});

	it('survives intermediate read errors without terminating', async () => {
		mockGetError();
		mockGet('running');
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenCalledWith('running', undefined);
		expect(get).toHaveBeenCalledTimes(2);
	});

	it('resolves the delay immediately when the signal is already aborted before the wait', async () => {
		// Abort during the pending GET so that by the time delay() runs the
		// signal is already aborted - exercises delay()'s early-return path.
		let resolveGet!: (v: unknown) => void;
		vi.mocked(get).mockReturnValueOnce(new Promise((r) => { resolveGet = r; }));
		const controller = new AbortController();
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
			controller.signal,
		);

		controller.abort();
		resolveGet({ status: 'stopped', uptime: 0 });

		await vi.waitFor(() => expect(promise).resolves.toBe(false));
	});

	it('aborts the delay wait when the signal fires during the poll interval', async () => {
		// GET never converges so the loop enters delay(); aborting mid-wait
		// exercises the abort event listener (clearTimeout + resolve).
		vi.mocked(get).mockResolvedValue({ status: 'stopped', uptime: 0 });
		const controller = new AbortController();
		const onTick = vi.fn();

		const promise = convergeSingle(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
			controller.signal,
		);

		// Flush the GET microtask so the loop is now inside delay().
		await vi.advanceTimersByTimeAsync(0);
		controller.abort();

		await vi.waitFor(() => expect(promise).resolves.toBe(false));
	});
});

describe('convergeBatch', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.mocked(post).mockReset();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('converges on the first tick when status matches', async () => {
		mockPost([{ cluster: 'default', vmid: 100, status: 'stopped' }]);
		const onTick = vi.fn();

		const promise = convergeBatch(
			{ cluster: 'default', vmid: 100 },
			'stopped',
			onTick,
		);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenCalledWith('stopped', undefined);
		expect(post).toHaveBeenCalledTimes(1);
	});

	it('converges after several polls', async () => {
		mockPost([{ cluster: 'default', vmid: 100, status: 'running' }]);
		mockPost([{ cluster: 'default', vmid: 100, status: 'running' }]);
		mockPost([{ cluster: 'default', vmid: 100, status: 'stopped' }]);
		const onTick = vi.fn();

		const promise = convergeBatch(
			{ cluster: 'default', vmid: 100 },
			'stopped',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenLastCalledWith('stopped', undefined);
		expect(post).toHaveBeenCalledTimes(3);
	});

	it('survives intermediate read errors without terminating', async () => {
		mockPostError();
		mockPost([{ cluster: 'default', vmid: 100, status: 'running' }]);
		const onTick = vi.fn();

		const promise = convergeBatch(
			{ cluster: 'default', vmid: 100 },
			'running',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);
		await vi.advanceTimersByTimeAsync(ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(true));

		expect(onTick).toHaveBeenCalledWith('running', undefined);
		expect(post).toHaveBeenCalledTimes(2);
	});

	it('expires gracefully after the timeout and reports not converged', async () => {
		vi.mocked(post).mockResolvedValue([
			{ cluster: 'default', vmid: 100, status: 'running' },
		] as never);
		const onTick = vi.fn();

		const promise = convergeBatch(
			{ cluster: 'default', vmid: 100 },
			'stopped',
			onTick,
		);

		await vi.advanceTimersByTimeAsync(ACTION_CONVERGE_TIMEOUT_MS + ACTION_POLL_MS);

		await vi.waitFor(() => expect(promise).resolves.toBe(false));

		expect(onTick).toHaveBeenLastCalledWith('running', undefined);
	});
});
