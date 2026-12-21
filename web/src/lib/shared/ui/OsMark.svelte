<script lang="ts">
	/**
	 * Small logo of the guest OS family reported by Proxmox (Tux, Windows).
	 * Unknown stays a neutral glyph rather than inventing a distinction, and
	 * the family is the logo's accessible name.
	 */
	import { osFamily, type OsFamily } from '#lib/shared/os-family.js';
	import { m } from '#lib/paraglide/messages.js';

	type Size = 'sm' | 'lg';

	interface Props {
		/** Proxmox `ostype` (l26, win11, ...). Empty when unknown. */
		ostype: string;
		size?: Size;
	}

	let { ostype, size = 'sm' }: Props = $props();

	const family = $derived<OsFamily>(osFamily(ostype));

	const labels: Record<OsFamily, () => string> = {
		linux: () => m['os.family.linux'](),
		windows: () => m['os.family.windows'](),
		other: () => m['os.family.unknown']()
	};

	const sizes: Record<Size, string> = { sm: 'h-5 w-5', lg: 'h-7 w-7' };
</script>

<svg
	class="shrink-0 {sizes[size]} {family === 'other' ? 'text-muted-foreground' : ''}"
	viewBox="0 0 24 24"
	role="img"
	aria-label={labels[family]()}
>
	{#if family === 'linux'}
		<!-- Simplified Tux: dark body, white belly, orange beak and feet. -->
		<ellipse cx="8.5" cy="21.4" rx="2.8" ry="1.2" fill="#f59e0b" />
		<ellipse cx="15.5" cy="21.4" rx="2.8" ry="1.2" fill="#f59e0b" />
		<ellipse cx="12" cy="12.5" rx="6.5" ry="9" fill="currentColor" class="text-foreground" />
		<ellipse cx="12" cy="15.5" rx="3.9" ry="5.4" fill="#fff" />
		<circle cx="10.2" cy="8.3" r="1.1" fill="#fff" />
		<circle cx="13.8" cy="8.3" r="1.1" fill="#fff" />
		<circle cx="10.3" cy="8.4" r="0.45" fill="#111" />
		<circle cx="13.7" cy="8.4" r="0.45" fill="#111" />
		<path d="M10.2 10.4Q12 9.4 13.8 10.4Q12 12.6 10.2 10.4Z" fill="#f59e0b" />
	{:else if family === 'windows'}
		<path fill="#0078d4" d="M3 3h8.5v8.5H3zM12.5 3H21v8.5h-8.5zM3 12.5h8.5V21H3zM12.5 12.5H21V21h-8.5z" />
	{:else}
		<!-- Unknown: a neutral monitor, never a fabricated family. -->
		<g fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
			<rect x="3" y="4.5" width="18" height="12" rx="2" />
			<path d="M8.5 20h7M12 16.5V20" />
		</g>
	{/if}
</svg>
