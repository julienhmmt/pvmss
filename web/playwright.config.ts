/// <reference types="node" />
// The reference is file-scoped on purpose: the app tsconfig's `types` allowlist
// deliberately omits "node" so Node globals cannot leak into browser code, but
// this config is a Node script and uses several process.env variables.
import { defineConfig, devices } from '@playwright/test';

const externalBaseURL = process.env.PVMSS_E2E_BASE_URL;
const baseURL = externalBaseURL ?? 'http://127.0.0.1:50101';
const baseOrigin = new URL(baseURL).origin;
const webServer = externalBaseURL
	? undefined
	: {
			// PVMSS and two mock Proxmox clusters. The suite assumes a fresh database
			// (admin-catalog expects an unapproved bridge, the others rely on what
			// it approves), so the script starts from none.
			command: '../.dev/demo.sh',
			env: {
				PVMSS_PORT: '50101',
				LOG_FORMAT: 'json',
				// The suite performs far more logins per minute than the per-IP
				// default of 10, so raise every limiter ceiling for the test server.
				PVMSS_RATE_LIMIT_MAX: '100000',
				// Short guard so nodes.spec.ts can exercise "wait it out, try again -
				// it works" (quickstart.md step 6) without a multi-second sleep.
				PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL: '2s'
			},
			// Answers 200 once PVMSS is configured with the clusters.
			url: 'http://127.0.0.1:18006/ready',
			gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 5000 },
			reuseExistingServer: !process.env.CI,
			timeout: 120 * 1000,
		};

export default defineConfig({
	testDir: './e2e',
	globalSetup: './e2e/support/wait-for-server.ts',
	// The specs share one stateful mock cluster (VM counts, approvals, refresh
	// guard), so they run in file order on one worker, locally as in CI.
	fullyParallel: false,
	workers: 1,
	forbidOnly: !!process.env.CI,
	// One retry captures a trace; a test that only passes on retry still fails CI.
	retries: process.env.CI ? 1 : 0,
	failOnFlakyTests: !!process.env.CI,
	reporter: process.env.CI ? [['list'], ['github'], ['html', { open: 'never' }]] : 'list',
	use: {
		baseURL,
		trace: 'on-first-retry',
		// The app follows the browser language when nothing is stored, while
		// most specs assert English strings. Seed the persisted preference once
		// here rather than repeating addInitScript in every spec.
		// chrome-ui.spec.ts opts out - it tests browser-language detection.
		storageState: {
			cookies: [],
			origins: [
				{
					origin: baseOrigin,
					localStorage: [{ name: 'pvmss-locale', value: 'en' }]
				}
			]
		}
	},
	projects: [
		{ name: 'chromium', use: { ...devices['Desktop Chrome'] } },
	],
	...(webServer ? { webServer } : {}),
});
