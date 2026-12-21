import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { paraglideVitePlugin } from '@inlang/paraglide-js';
import { readFileSync } from 'node:fs';
import { defineConfig } from 'vite';

// @lix-js/sdk (used by @inlang/paraglide-js during buildStart) schedules 30s
// WASM timers via globalThis.setTimeout without calling .unref(), which otherwise
// keeps `vite build` hanging for ~25s after adapter-static finishes writing build/.
const originalSetTimeout = globalThis.setTimeout;
globalThis.setTimeout = Object.assign(
	function (...args: Parameters<typeof originalSetTimeout>): ReturnType<typeof originalSetTimeout> {
		const timer = originalSetTimeout(...args);
		const maybeTimeout = timer as unknown as { unref?: () => void };
		if (args[1] === 30_000 && typeof maybeTimeout?.unref === 'function') {
			maybeTimeout.unref();
		}
		return timer;
	},
	originalSetTimeout
);

const backendUrl = process.env.VITE_BACKEND_URL ?? 'http://localhost:50000';

// Backend behind mutual TLS (.dev/docker-compose.dev.yml): VITE_BACKEND_TLS_DIR
// holds the dev PKI; the proxy presents proxy-client.crt and trusts ca.crt.
const tlsDir = process.env.VITE_BACKEND_TLS_DIR;
const backendTarget = tlsDir
	? (() => {
			const u = new URL(backendUrl);
			return {
				protocol: u.protocol,
				host: u.hostname,
				port: Number(u.port) || 443,
				ca: readFileSync(`${tlsDir}/ca.crt`),
				cert: readFileSync(`${tlsDir}/proxy-client.crt`),
				key: readFileSync(`${tlsDir}/proxy-client.key`)
			};
		})()
	: backendUrl;

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			preprocess: vitePreprocess(),
			adapter: adapter({ fallback: 'index.html' }),
			compilerOptions: { runes: true }
		}),
		paraglideVitePlugin({
			project: './project.inlang',
			outdir: './src/lib/paraglide',
			emitTsDeclarations: true
		})
	],
	server: {
		host: '0.0.0.0',
		port: 5173,
		strictPort: true,
		// Allow any hostname in development so the server is agnostic of the URL
		// used to reach it (localhost or any other internal DNS/hosts entry).
		allowedHosts: true,
		// Public origin used for asset URLs and HMR base when behind a proxy.
		origin: process.env.ORIGIN || 'http://localhost:5173',
		watch: {
			// Polling is required inside Docker bind-mount containers where
			// inotify doesn't fire reliably for host-side file changes.
			usePolling: true,
			interval: 1000
		},
		hmr: {
			// Do NOT set hmr.host - it must be a string hostname; passing true
			// stringifies to "true" and the browser tries wss://true/ (DNS
			// failure). Omitting it lets the Vite client infer the host from
			// the page URL, so HMR works for any proxy/OrbStack URL.
			port: 5173,
			// When ORIGIN is set (e.g. a TLS-terminating proxy on a
			// standard port), emit protocol +
			// clientPort derived from it. Vite client URL selection order:
			// clientPort > hmr.port > server.port.
			...(process.env.ORIGIN
				? (() => {
						try {
							const u = new URL(process.env.ORIGIN);
							const isHttps = u.protocol === 'https:';
							const explicitPort = u.port
								? Number(u.port)
								: isHttps
									? 443
									: 80;
							return {
								protocol: isHttps ? ('wss' as const) : ('ws' as const),
								clientPort: explicitPort
							};
						} catch {
							return {};
						}
					})()
				: {})
		},
		proxy: {
			// The web app uses same-origin /api/v1/* fetches. In dev, Vite
			// proxies these to the Go backend. changeOrigin is intentionally
			// false: the server's WebSocket origin check (vm_console.go)
			// compares the Origin header's host to r.Host. Preserving the
			// browser's Host header keeps them in sync; rewriting it would
			// cause a mismatch and reject the console WebSocket.
			'/api': {
				target: backendTarget,
				ws: true
			},
			// The app polls /health for its "service unreachable" banner.
			'/health': { target: backendTarget }
		}
	}
});
