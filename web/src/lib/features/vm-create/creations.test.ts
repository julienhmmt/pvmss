import { describe, expect, it } from 'vitest';
import { createWarningMessage, creationNotification, leftStopped, type VmCreation } from './creations';
import { m } from '#lib/paraglide/messages.js';

function creation(changes: Partial<VmCreation> = {}): VmCreation {
	return {
		id: 7, cluster: 'default', vmid: 101, name: 'web-01', upid: 'UPID:pve:1', kind: 'vm_create', status: 'done',
		warnings: [], createdAt: '2026-12-27T10:00:00Z', finishedAt: '2026-12-27T10:02:00Z', ...changes
	};
}

describe('createWarningMessage', () => {
	it.each([
		['the pvmss tag could not be set; the VM was left stopped', m['toast.vmCreateTagWarning']],
		['the hardware settings could not be applied', m['toast.vmCreateHardwareWarning']],
		['the disk could not be resized', m['toast.vmCreateResizeWarning']],
		['the login could not be applied; the VM was left stopped', m['toast.vmCreateLoginWarning']],
		['the network address could not be applied; the VM was left stopped', m['toast.vmCreateAddressWarning']],
		['the VM could not be started; the VM was left stopped', m['toast.vmCreateStartWarning']],
		['something new', m['toast.vmCreatePartialWarning']]
	] as const)('translates "%s"', (warning, message) => {
		expect(createWarningMessage(warning, 'web-01')).toBe(message({ name: 'web-01' }));
	});

	it('names the disk that could not be added', () => {
		expect(createWarningMessage('extra disk 2 could not be added; the VM was left stopped', 'web-01'))
			.toBe(m['toast.vmCreateExtraDiskWarning']({ name: 'web-01', index: 2 }));
	});
});

describe('creationNotification', () => {
	it('says nothing while the clone runs', () => {
		expect(creationNotification(creation({ status: 'running' }))).toBeNull();
	});

	it('keeps a stable id and the time the clone ended', () => {
		expect(creationNotification(creation())).toMatchObject({ id: 'creation-7', kind: 'success', at: '2026-12-27T10:02:00Z' });
	});

	it('reports every warning', () => {
		const warnings = ['the hardware settings could not be applied', 'the disk could not be resized'];
		expect(creationNotification(creation({ warnings }))).toMatchObject({
			kind: 'warning',
			message: warnings.map((warning) => createWarningMessage(warning, 'web-01')).join(' ')
		});
	});

	it('gives the reason of a failure', () => {
		const notice = creationNotification(creation({ status: 'failed', error: 'storage full' }));
		expect(notice?.kind).toBe('error');
		expect(notice?.message).toContain('storage full');
	});

	it('tells the user to check an interrupted machine', () => {
		expect(creationNotification(creation({ status: 'interrupted' }))).toMatchObject({
			kind: 'error', message: m['task.creationInterrupted']({ name: 'web-01' })
		});
	});
});

it('knows which warnings left the machine stopped', () => {
	expect(leftStopped(creation({ warnings: ['the disk could not be resized'] }))).toBe(false);
	expect(leftStopped(creation({ warnings: ['the VM could not be started; the VM was left stopped'] }))).toBe(true);
});
