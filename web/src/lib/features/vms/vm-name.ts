/** VM names are DNS labels: lowercase letters, digits, hyphens, max 63. */
const VM_NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** The name PVMSS sends: trimmed, capital letters converted (the server does the same). */
export function normalizeVmName(name: string): string {
	return name.trim().toLowerCase();
}

/** True when the name is valid once normalized. */
export function isValidVmName(name: string): boolean {
	return VM_NAME.test(normalizeVmName(name));
}

/** True when the name is accepted, but its capital letters will be converted. */
export function willLowercaseVmName(name: string): boolean {
	return isValidVmName(name) && normalizeVmName(name) !== name.trim();
}
