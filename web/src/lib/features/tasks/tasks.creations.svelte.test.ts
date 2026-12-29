import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { POLL_INTERVAL_MS, TASK_BUDGET_MS, TaskTrayStore, type TrackedTask } from './tasks.svelte';
import type { VmCreation } from '#lib/features/vm-create/creations.js';
import { m } from '#lib/paraglide/messages.js';

const running: VmCreation = {
	id: 7, cluster: 'default', vmid: 101, name: 'web-01', upid: 'UPID:pve:1', kind: 'vm_create', status: 'running',
	warnings: [], createdAt: '2026-12-27T10:00:00Z'
};

/** Serves the creation list; every other call (inventory refresh) succeeds. */
function serve(current: () => VmCreation[]): ReturnType<typeof vi.fn> {
	const fetchMock = vi.fn((url: string) =>
		Promise.resolve(new Response(JSON.stringify(url.includes('/vm-creations') ? { items: current() } : {}), {
			status: 200, headers: { 'Content-Type': 'application/json' }
		}))
	);
	vi.stubGlobal('fetch', fetchMock);
	return fetchMock;
}

describe('TaskTrayStore following a clone', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllGlobals();
	});

	it('resumes a running clone once and reports its warnings when it ends', async () => {
		let items = [running];
		const fetchMock = serve(() => items);
		const tray = new TaskTrayStore();
		const done: TrackedTask[] = [];
		tray.onTaskOk((task) => done.push(task));

		tray.resume([running, { ...running, id: 6, upid: 'UPID:old', status: 'done' }]);
		tray.resume([running]);
		expect(tray.tasks).toHaveLength(1);

		// Longer than an ordinary creation task: the server still follows it.
		await vi.advanceTimersByTimeAsync(TASK_BUDGET_MS.vm_create + POLL_INTERVAL_MS);
		expect(tray.tasks).toHaveLength(1);
		expect(fetchMock.mock.calls.some(([url]) => String(url).includes('/tasks/'))).toBe(false);

		items = [{ ...running, status: 'done', finishedAt: '2026-12-27T10:11:00Z', warnings: ['the VM could not be started; the VM was left stopped'] }];
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

		expect(tray.tasks).toHaveLength(0);
		expect(tray.toast).toMatchObject({ id: 'creation-7', kind: 'warning', message: m['toast.vmCreateStartWarning']({ name: 'web-01' }) });
		expect(done).toMatchObject([{ vmid: 101, expectedStatus: 'stopped' }]);
	});

	it('reports a failed clone to the error listeners', async () => {
		serve(() => [{ ...running, status: 'failed', error: 'storage full' }]);
		const tray = new TaskTrayStore();
		const failed = vi.fn();
		tray.onTaskError(failed);

		tray.resume([running]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

		expect(failed).toHaveBeenCalledOnce();
		expect(tray.toast?.message).toContain('storage full');
	});

	it('keeps following a clone while the server restarts', async () => {
		let answer = (): Response => new Response('{}', { status: 502 });
		vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(answer())));
		const tray = new TaskTrayStore();
		tray.resume([running]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS * 6);
		expect(tray.tasks).toHaveLength(1);
		expect(tray.toast).toBeNull();

		answer = () => new Response(JSON.stringify({ items: [{ ...running, status: 'interrupted' }] }), { headers: { 'Content-Type': 'application/json' } });
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
		expect(tray.tasks).toHaveLength(0);
		expect(tray.toast).toMatchObject({ id: 'creation-7', kind: 'error' });
	});

	it('follows a clone again after an expired session', async () => {
		vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('{}', { status: 401 }))));
		const tray = new TaskTrayStore();
		tray.resume([running]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

		serve(() => [{ ...running, status: 'done' }]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS * 3);
		expect(tray.tasks).toHaveLength(1);

		tray.resume([running]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
		expect(tray.tasks).toHaveLength(0);
	});

	it('stops following a clone the server no longer knows', async () => {
		serve(() => []);
		const tray = new TaskTrayStore();
		tray.resume([running]);
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

		expect(tray.tasks).toHaveLength(0);
		expect(tray.toast?.message).toBe(m['task.taskNoLongerKnown']({ name: 'web-01' }));
	});
});
