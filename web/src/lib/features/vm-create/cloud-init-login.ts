import { m } from '#lib/paraglide/messages.js';

/** The account a clone gets on its first boot (server: vm.CloudInitRequest). */
export interface CloudInitRequest {
	user: string;
	password?: string;
	sshKeys?: string[];
}

/** The login fields as typed; `sshKeys` holds one public key per line. */
export interface LoginFields {
	user: string;
	password: string;
	sshKeys: string;
}

export interface LoginErrors {
	user: string | null;
	password: string | null;
	sshKeys: string | null;
}

export const NO_LOGIN_ERRORS: LoginErrors = { user: null, password: null, sshKeys: null };

// Same rules as server/internal/vm/cloudinit_login.go. Keep them in sync.
const USER_PATTERN = /^[a-z_][a-z0-9_-]{0,31}$/;
const RESERVED_USERS = new Set(['root', 'y', 'n', 'yes', 'no', 'on', 'off', 'true', 'false', 'null']);
const PASSWORD_PATTERN = /^[ -~]{8,128}$/;
const SSH_KEY_PATTERN =
	/^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com)\s+[A-Za-z0-9+/]+=*(\s.*)?$/;
const MAX_SSH_KEYS = 10;

function keyLines(text: string): string[] {
	return text
		.split(/\r?\n/)
		.map((line) => line.trim())
		.filter((line) => line !== '');
}

/** The login an existing machine already has. */
export interface CurrentLogin {
	user: string;
	passwordSet: boolean;
}

/** Validates the fields together. On creation (no `current`), all empty is
 *  valid: the clone then keeps the template's own account. On a change, the
 *  current user name is always allowed and a stored password can be kept. */
export function loginErrors(fields: LoginFields, current?: CurrentLogin): LoginErrors {
	const keys = keyLines(fields.sshKeys);
	if (!current && fields.user === '' && fields.password === '' && keys.length === 0) return NO_LOGIN_ERRORS;
	const sameUser = fields.user !== '' && fields.user === current?.user;
	return {
		user: sameUser || (USER_PATTERN.test(fields.user) && !RESERVED_USERS.has(fields.user)) ? null : m['vms.create.login.errorUser'](),
		password:
			fields.password === ''
				? keys.length === 0 && !current?.passwordSet
					? m['vms.create.login.errorNoSecret']()
					: null
				: PASSWORD_PATTERN.test(fields.password)
					? null
					: m['vms.create.login.errorPassword'](),
		sshKeys: keys.length <= MAX_SSH_KEYS && keys.every((key) => SSH_KEY_PATTERN.test(key)) ? null : m['vms.create.login.errorSshKeys']()
	};
}

/** Builds the request field, or undefined when no login was typed. */
export function loginRequest(fields: LoginFields): CloudInitRequest | undefined {
	const sshKeys = keyLines(fields.sshKeys);
	if (fields.user === '' && fields.password === '' && sshKeys.length === 0) return undefined;
	return {
		user: fields.user,
		...(fields.password !== '' && { password: fields.password }),
		...(sshKeys.length > 0 && { sshKeys })
	};
}
