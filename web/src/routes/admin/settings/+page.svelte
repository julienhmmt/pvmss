<script lang="ts">
	import { onMount } from 'svelte';
	import { currentUrl, writeUrl } from '#lib/shared/shallow-url.js';
	import { setAuditLogContext } from '#lib/features/admin-audit/auditLog.svelte.js';
	import { setAuditRetentionContext } from '#lib/features/admin-audit/auditRetention.svelte.js';
	import { setLogLevelContext } from '#lib/features/admin-logging/logLevel.svelte.js';
	import LogLevelPanel from '#lib/features/admin-logging/LogLevelPanel.svelte';
	import { setWebhookContext } from '#lib/features/admin-notifications/webhook.svelte.js';
	import SMTPPanel from '#lib/features/admin-notifications/SMTPPanel.svelte';
	import WebhookPanel from '#lib/features/admin-notifications/WebhookPanel.svelte';
	import { setDbOpsContext } from '#lib/features/admin-db/dbOps.svelte.js';
	import { setAdminAccountsContext } from '#lib/features/admin-accounts/accounts.svelte.js';
	import AccountsPanel from '#lib/features/admin-accounts/AccountsPanel.svelte';
	import { getSessionContext } from '#lib/features/auth/session.svelte.js';
	import AuditLogPanel from '#lib/features/admin-audit/AuditLogPanel.svelte';
	import AuditRetentionPanel from '#lib/features/admin-audit/AuditRetentionPanel.svelte';
	import ExportPanel from '#lib/features/admin-db/ExportPanel.svelte';
	import ImportPanel from '#lib/features/admin-db/ImportPanel.svelte';
	import PageHeader from '#lib/shared/ui/PageHeader.svelte';
	import Tabs from '#lib/shared/ui/Tabs.svelte';
	import { m } from '#lib/paraglide/messages.js';

	type SettingsTab = 'audit' | 'logging' | 'notifications' | 'database' | 'accounts';

	const session = getSessionContext();

	const auditor = $derived(session.role === 'auditor');
	const SETTINGS_TABS = $derived([
		{ id: 'audit', label: () => m['admin.settings.tabAudit']() },
		...(auditor ? [] : [
			{ id: 'logging', label: () => m['admin.settings.tabLogging']() },
			{ id: 'notifications', label: () => m['admin.settings.tabNotifications']() },
			{ id: 'database', label: () => m['admin.settings.tabDatabase']() }
		]),
		...(session.isOwner ? [{ id: 'accounts', label: () => m['admin.settings.tabAccounts']() }] : [])
	]);

	function parseTab(raw: string | null): SettingsTab {
		if (auditor) return 'audit';
		if (raw === 'logging' || raw === 'notifications' || raw === 'database') return raw;
		if (raw === 'accounts' && session.isOwner) return raw;
		return 'audit';
	}

	// The active tab is local state mirrored into the URL via writeUrl
	// (shallow, no navigation): deep links and back/forward land on the
	// right panel; absent or unknown ?tab= falls back to audit.
	let activeTab: SettingsTab = $derived(parseTab(currentUrl().searchParams.get('tab')));

	function selectTab(id: string): void {
		const tab: SettingsTab = parseTab(id);
		if (tab === activeTab) return;
		activeTab = tab;
		const url = new URL(currentUrl().href);
		if (tab === 'audit') url.searchParams.delete('tab');
		else url.searchParams.set('tab', tab);
		writeUrl(url, { replace: true });
	}

	const auditStore = setAuditLogContext();
	const retentionStore = setAuditRetentionContext();
	const logLevelStore = setLogLevelContext();
	const webhookStore = setWebhookContext();
	const accountsStore = setAdminAccountsContext();
	setDbOpsContext();

	onMount(() => {
		void auditStore.load();
		if (auditor) return;
		void retentionStore.load();
		void logLevelStore.load();
		void webhookStore.load();
		if (session.isOwner) void accountsStore.load();
	});
</script>

<svelte:head>
	<title>{m['admin.settings.title']()}</title>
</svelte:head>

<PageHeader title={m['admin.settings.heading']()} eyebrow={m['chrome.adminNav.system']()} />

<Tabs tabs={SETTINGS_TABS} look="folder" bind:active={() => activeTab, selectTab} />

{#if activeTab === 'audit'}
	<div id="panel-audit" role="tabpanel" aria-labelledby="tab-audit" class="pv-tabpanel">
		<AuditLogPanel />
	</div>
{:else if activeTab === 'logging'}
	<div id="panel-logging" role="tabpanel" aria-labelledby="tab-logging" class="pv-tabpanel space-y-6">
		<LogLevelPanel />
		<AuditRetentionPanel />
	</div>
{:else if activeTab === 'notifications'}
	<div id="panel-notifications" role="tabpanel" aria-labelledby="tab-notifications" class="pv-tabpanel space-y-6">
		<WebhookPanel />
		<SMTPPanel />
	</div>
{:else if activeTab === 'accounts'}
	<div id="panel-accounts" role="tabpanel" aria-labelledby="tab-accounts" class="pv-tabpanel">
		<AccountsPanel ownerUsername={session.principal?.provider === 'local' ? session.principal.username : undefined} />
	</div>
{:else}
	<div id="panel-database" role="tabpanel" aria-labelledby="tab-database" class="pv-tabpanel space-y-6">
		<ExportPanel />
		<ImportPanel />
	</div>
{/if}
