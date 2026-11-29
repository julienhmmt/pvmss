const SERVER_TIMEOUT_MS = 60_000;
const SERVER_POLL_MS = 500;

/** Waits for an externally managed e2e server before Playwright starts. */
export default async function waitForServer(): Promise<void> {
	const baseURL = process.env.PVMSS_E2E_BASE_URL;
	if (!baseURL) return;
	const healthURL = new URL('/health', baseURL);
	const deadline = Date.now() + SERVER_TIMEOUT_MS;
	let lastError: unknown;
	while (Date.now() < deadline) {
		try {
			const response = await fetch(healthURL);
			if (response.ok) return;
			lastError = new Error(`health check returned HTTP ${response.status}`);
		} catch (error: unknown) {
			lastError = error;
		}
		await new Promise<void>((resolve) => setTimeout(resolve, SERVER_POLL_MS));
	}
	throw new Error(`e2e server did not become healthy within ${SERVER_TIMEOUT_MS / 1000}s`, { cause: lastError });
}
