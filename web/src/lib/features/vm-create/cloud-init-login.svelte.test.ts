import { beforeAll, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import { loginErrors, loginRequest, NO_LOGIN_ERRORS } from './cloud-init-login';
import { VmCreateStore } from './create.svelte';

const KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g';
const empty = { user: '', password: '', sshKeys: '' };

function storeWithTemplates(): VmCreateStore {
	const store = new VmCreateStore();
	const template = { node: 'pve-node-01', diskSizeGB: 8, diskStorage: 'local-lvm', diskBus: 'scsi', diskCount: 1 };
	store.catalog = {
		cluster: 'default',
		nodes: ['pve-node-01'],
		storages: [],
		bridges: [],
		isos: [],
		profiles: [],
		templates: [
			{ ...template, vmid: 9000, name: 'debian', cloudInitCapable: true },
			{ ...template, vmid: 9001, name: 'appliance', cloudInitCapable: false }
		],
		tags: []
	};
	store.setSimpleSource('template');
	store.templateId = 9000;
	return store;
}

describe('cloud-init login', () => {
	beforeAll(() => setLocale('en', { reload: false }));

	it('accepts no login at all', () => {
		expect(loginErrors(empty)).toEqual(NO_LOGIN_ERRORS);
		expect(loginRequest({ ...empty, sshKeys: ' \n ' })).toBeUndefined();
	});

	it('accepts a password, keys, or both', () => {
		expect(loginErrors({ user: 'alice', password: 'correct horse', sshKeys: '' })).toEqual(NO_LOGIN_ERRORS);
		expect(loginErrors({ user: 'alice', password: '', sshKeys: `${KEY} alice@laptop\n\n${KEY}\n` })).toEqual(NO_LOGIN_ERRORS);
	});

	it.each(['', 'root', 'yes', 'Alice', '1alice', 'al ice'])('refuses the user name "%s"', (user) => {
		expect(loginErrors({ user, password: 'correct horse', sshKeys: '' }).user).toBe(m['vms.create.login.errorUser']());
	});

	it.each(['short', 'motdepassé'])('refuses the password "%s"', (password) => {
		expect(loginErrors({ user: 'alice', password, sshKeys: '' }).password).toBe(m['vms.create.login.errorPassword']());
	});

	it('asks for a password or a key', () => {
		expect(loginErrors({ ...empty, user: 'alice' }).password).toBe(m['vms.create.login.errorNoSecret']());
	});

	it('refuses a private key and more than 10 keys', () => {
		const error = m['vms.create.login.errorSshKeys']();
		expect(loginErrors({ user: 'alice', password: '', sshKeys: '-----BEGIN OPENSSH PRIVATE KEY-----' }).sshKeys).toBe(error);
		expect(loginErrors({ user: 'alice', password: '', sshKeys: Array(11).fill(KEY).join('\n') }).sshKeys).toBe(error);
	});

	it('sends the login only for a template that supports it', () => {
		const store = storeWithTemplates();
		store.loginUser = ' alice ';
		store.loginSshKeys = `${KEY}\n`;
		expect(store.buildRequest().cloudInit).toEqual({ user: 'alice', sshKeys: [KEY] });

		store.loginUser = 'root';
		expect(store.loginValid()).toBe(false);

		store.templateId = 9001;
		expect(store.loginValid()).toBe(true);
		expect(store.buildRequest().cloudInit).toBeUndefined();
	});
});
