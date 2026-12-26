<script lang="ts">
	/**
	 * DeleteTemplateDialog - deletes a template from Proxmox, which cannot be
	 * undone: the administrator types its name first. Forgetting the approval
	 * of a template already gone is RemoveApprovalDialog.
	 */
	import { getAdminCatalogContext, type AdminTemplate } from './admin-catalog.svelte';
	import { ApiRequestError } from '#lib/shared/api/client.js';
	import ConfirmDialog from '#lib/shared/ui/ConfirmDialog.svelte';
	import { getToastContext } from '#lib/shared/ui/toast.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		/** The template to delete; null keeps the dialog closed. */
		template: AdminTemplate | null;
	}

	let { template = $bindable(null) }: Props = $props();

	const store = getAdminCatalogContext();
	const toast = getToastContext();

	let deleting = $state(false);
	let error = $state<string | null>(null);

	function close(): void {
		if (deleting) return;
		template = null;
		error = null;
	}

	async function confirm(): Promise<void> {
		if (template === null || deleting) return;
		const { vmid, name } = template;
		deleting = true;
		error = null;
		try {
			await store.destroyTemplate(vmid, name);
			template = null;
			toast.success(m['admin.templates.deleteSuccess']({ name }));
		} catch (err) {
			error = err instanceof ApiRequestError ? err.message : m['admin.templates.deleteError']();
		} finally {
			deleting = false;
		}
	}
</script>

<ConfirmDialog
	open={template !== null}
	title={m['admin.templates.deleteTitle']({ name: template?.name ?? '', vmid: template?.vmid ?? 0 })}
	message={m['admin.templates.deleteBody']()}
	confirmText={template?.name ?? ''}
	confirmLabel={m['common.deletePermanently']()}
	cancelLabel={m['common.cancel']()}
	confirming={deleting}
	{error}
	testId="template-delete-confirm"
	onConfirm={() => void confirm()}
	onClose={close}
/>
