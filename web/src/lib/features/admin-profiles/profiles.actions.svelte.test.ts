import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiErrorText, sent, stubApiError, stubApiOk } from '../../../test/stub-api';
import { AdminProfilesStore, parseProfileDraftJson, parseProfileExport, type AdminProfile } from './profiles.svelte';

const profile = (id: string, extra: Partial<AdminProfile> = {}): AdminProfile => ({
	id, label: id, sockets: 1, cpuCores: 1, memoryMB: 512, diskGB: 10, bus: 'scsi', enabled: true, description: '', ...extra
});
const base = '/api/v1/admin/profiles';

function makeStore(): AdminProfilesStore {
	const store = new AdminProfilesStore();
	store.cluster = 'pve';
	store.profiles = [profile('b', { memoryMB: 1024, diskGB: 30 }), profile('a', { diskGB: 20 })];
	return store;
}

const ids = (store: AdminProfilesStore) => store.profiles.map((p) => p.id);

afterEach(() => vi.unstubAllGlobals());

describe('AdminProfilesStore actions', () => {
	it('removes and toggles a profile', async () => {
		const fetchMock = stubApiOk();
		const store = makeStore();
		await store.toggle('a', false);
		expect(store.profiles[1]?.enabled).toBe(false);
		await store.remove('a');
		expect(ids(store)).toEqual(['b']);
		expect(sent(fetchMock)).toEqual([`POST ${base}/a/toggle`, `DELETE ${base}/a?cluster=pve`]);
	});

	it('rethrows a refused removal or toggle', async () => {
		stubApiError('in use');
		const store = makeStore();
		await expect(store.remove('a')).rejects.toThrow();
		await expect(store.toggle('a', false)).rejects.toThrow();
		expect(store.saveError).toBe(apiErrorText());
		expect(ids(store)).toEqual(['b', 'a']);
	});

	it('moves a profile and ignores a move past the end', async () => {
		const fetchMock = stubApiOk();
		const store = makeStore();
		await store.move('a', 1);
		expect(fetchMock).not.toHaveBeenCalled();
		await store.move('a', -1);
		expect(ids(store)).toEqual(['a', 'b']);
	});

	it('restores the order when saving it fails', async () => {
		stubApiError('nope');
		const store = makeStore();
		await store.move('a', -1);
		expect(ids(store)).toEqual(['b', 'a']);
		expect(store.saveError).toBe(apiErrorText());
	});

	it('imports then reloads, and reports a refused import', async () => {
		stubApiOk([]);
		const store = makeStore();
		expect(await store.importProfiles(['pve'], true, [profile('a')])).toEqual([]);
		stubApiError('bad file');
		expect(await store.importProfiles(['pve'], true, [])).toBeNull();
		expect(store.saveError).toBe(apiErrorText());
	});

	it('exports the selection only', () => {
		const store = makeStore();
		store.selected.add('a');
		expect(parseProfileExport(store.exportContent()).map((p) => p.id)).toEqual(['a']);
	});

	it.each(['id', 'label', 'memoryMB', 'diskGB'] as const)('sorts by %s', (column) => {
		const store = makeStore();
		store.setSort(column);
		expect(store.filteredProfiles.map((p) => p.id)).toEqual(['a', 'b']);
		store.setSort(column);
		expect(store.filteredProfiles.map((p) => p.id)).toEqual(['b', 'a']);
		expect(store.canReorder).toBe(false);
		expect(store.busOptions).toEqual(['scsi']);
	});
});

describe('parseProfileDraftJson', () => {
	const draft = { label: 'S', sockets: 1, cpuCores: 1, memoryMB: 512, diskGB: 10, bus: 'scsi', description: '' };

	it('accepts a complete draft', () => {
		expect(parseProfileDraftJson(JSON.stringify(draft))).toEqual(draft);
	});

	it.each([
		'{',
		'[]',
		JSON.stringify({ ...draft, extra: 1 }),
		JSON.stringify({ label: 'S' }),
		JSON.stringify({ ...draft, label: 3 }),
		JSON.stringify({ ...draft, label: ' ' }),
		JSON.stringify({ ...draft, bus: 'nvme' }),
		JSON.stringify({ ...draft, description: 'x'.repeat(501) }),
		JSON.stringify({ ...draft, sockets: 1.5 }),
		JSON.stringify({ ...draft, memoryMB: 64 })
	])('rejects %s', (text) => {
		expect(() => parseProfileDraftJson(text)).toThrow();
	});
});
