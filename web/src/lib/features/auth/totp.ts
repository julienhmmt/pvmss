import { m } from '#lib/paraglide/messages.js';
import { ApiRequestError } from '#lib/shared/api/client.js';

/** A TOTP code, or a recovery key in any case (lowercased before sending). */
export const LOGIN_CODE_PATTERN = '\\s*([0-9]{6,8}|[0-9a-fA-F]{4}(-[0-9a-fA-F]{4}){3})\\s*';

const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

/** 32 base32 characters (160 bits), the secret shape the Proxmox GUI generates. */
export function newTotpSecret(): string {
	return Array.from(crypto.getRandomValues(new Uint8Array(32)), (byte) => BASE32[byte & 0x1f]).join('');
}

/** Same parameters as the server's cluster.TOTPURI; only the account label may differ. */
export function totpUri(account: string, secret: string): string {
	return `otpauth://totp/PVMSS:${encodeURIComponent(account)}?secret=${secret}&period=30&digits=6&algorithm=SHA1&issuer=PVMSS`;
}

const ENROLL_ERRORS: Partial<Record<string, () => string>> = {
	totp_unsupported: m['login.error.totpUnsupported'],
	totp_invalid_code: m['totp.error.invalidCode'],
	totp_already_enabled: m['totp.error.alreadyEnabled'],
	totp_requires_tls: m['totp.error.requiresTls'],
	realm_required: m['totp.error.realmRequired'],
	totp_code_required: m['totp.error.codeRequired'],
	totp_not_enabled: m['totp.error.notEnabled'],
	invalid_credentials: m['totp.error.invalidCredentials'],
	rate_limited: m['error.rate_limited']
};

export function totpErrorMessage(error: unknown): string {
	const translated = error instanceof ApiRequestError ? ENROLL_ERRORS[error.code] : undefined;
	return (translated ?? m['totp.error.generic'])();
}
