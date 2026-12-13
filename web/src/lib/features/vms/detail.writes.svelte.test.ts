import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiErrorText, sent, stubApiError, stubApiOk } from '../../../test/stub-api';
import { optimisticStatus, VmDetailStore, type VmDetailEntity } from './detail.svelte';

const entity = { cluster: 'default', vmid: 100, name: 'web-01', status: 'stopped' } as VmDetailEntity;
const base = '/api/v1/vms/default/100';

function makeStore(): VmDetailStore {
	const store = new VmDetailStore('default', 100);
	store.entity = entity;
	return store;
}

type Write = [string, (s: VmDetailStore) => Promise<unknown>, string, Extract<keyof VmDetailStore, `${string}Error`>, Extract<keyof VmDetailStore, `${string}InFlight` | `serialEnabling`>];

const writes: Write[] = [
	['serial', (s) => s.enableSerialConsole(), `POST ${base}/serial`, 'serialEnableError', 'serialEnabling'],
	['retrofit', (s) => s.retrofitSeaBIOS(true), `POST ${base}/retrofit-seabios`, 'retrofitError', 'retrofitInFlight'],
	['add disk', (s) => s.addDisk('scsi', 'local', 10), `POST ${base}/disks`, 'diskError', 'diskInFlight'],
	['resize disk', (s) => s.resizeDisk('scsi0', 20), `PUT ${base}/disks/scsi0/resize`, 'diskError', 'diskInFlight'],
	['delete disk', (s) => s.deleteDisk('scsi0'), `DELETE ${base}/disks/scsi0`, 'diskError', 'diskInFlight'],
	['cdrom', (s) => s.setCdrom('mount', 'local:iso/a.iso'), `PATCH ${base}/cdrom`, 'writeError', 'cdromInFlight'],
	['network', (s) => s.updateNetwork([]), `PUT ${base}/network`, 'writeError', 'networkInFlight'],
	['hardware', (s) => s.updateHardware({ cores: 2 }), `PUT ${base}/hardware`, 'writeError', 'hardwareInFlight'],
	['rename', (s) => s.patch('web-02', ''), `PATCH ${base}`, 'patchError', 'patchInFlight'],
	['lease', (s) => s.extendLease(7), `PUT ${base}/lease`, 'leaseError', 'leaseInFlight']
];

afterEach(() => vi.unstubAllGlobals());

describe.each(writes)('VmDetailStore %s', (_name, run, request, errorKey, busyKey) => {
	it('calls its route and leaves no error', async () => {
		const fetchMock = stubApiOk(entity);
		const store = makeStore();
		await run(store);
		expect(sent(fetchMock)).toContain(request);
		expect(store[errorKey]).toBeNull();
		expect(store[busyKey]).toBe(false);
	});

	it('shows the server message and releases the busy flag', async () => {
		stubApiError('refused');
		const store = makeStore();
		await run(store);
		expect(store[errorKey]).toBe(apiErrorText());
		expect(store[busyKey]).toBe(false);
	});
});

describe('VmDetailStore.delete', () => {
	it('marks the VM deleted, forcing when asked', async () => {
		const fetchMock = stubApiOk({ status: 'deleted' });
		const store = makeStore();
		await store.delete(true);
		expect(sent(fetchMock)).toEqual([`DELETE ${base}?force=true`]);
		expect(store.deleted).toBe(true);
	});

	it('keeps the error code so the dialog can offer a force stop', async () => {
		stubApiError('running', 409, 'vm_running');
		const store = makeStore();
		await store.delete();
		expect(store.deleted).toBe(false);
		expect(store.deleteErrorCode).toBe('vm_running');
	});
});

describe('VmDetailStore audit', () => {
	const items = [{ id: 1, timestamp: '2026-01-02T00:00:00Z' }, { id: 2, timestamp: '2025-01-01T00:00:00Z' }];

	it('loads one page', async () => {
		stubApiOk({ items, total: 2, page: 1, pageSize: 50 });
		const store = makeStore();
		await store.audit();
		expect(store.auditItems).toEqual(items);
		expect(store.auditTotal).toBe(2);
	});

	it('reports a load failure', async () => {
		stubApiError('nope');
		const store = makeStore();
		await store.audit(2);
		expect(store.auditError).toBe(apiErrorText());
	});

	it('walks the pages and applies the cutoff', async () => {
		stubApiOk({ items, total: 4, page: 1, pageSize: 2 });
		const store = makeStore();
		expect(await store.auditAll()).toHaveLength(4);
		expect(await store.auditAll(Date.parse('2026-01-01T00:00:00Z'))).toEqual([items[0]]);
	});
});

it.each([['reboot', 'running'], ['shutdown', 'stopped'], ['pause', 'paused']] as const)(
	'optimisticStatus(%s) is %s',
	(kind, want) => expect(optimisticStatus(kind)).toBe(want)
);
