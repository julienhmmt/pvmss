/**
 * The `n` shortcut: pages mark their primary create button with
 * data-shortcut="new". Returns true when a button was clicked, so the caller
 * can preventDefault. Skipped while a dialog is open (programmatic clicks
 * bypass the modal's inertness).
 */
export function clickCreateShortcut(root: ParentNode = document): boolean {
	if (root.querySelector('dialog[open]') !== null) return false;
	const create = root.querySelector<HTMLButtonElement>('[data-shortcut="new"]:not([disabled])');
	if (create === null) return false;
	create.click();
	return true;
}
