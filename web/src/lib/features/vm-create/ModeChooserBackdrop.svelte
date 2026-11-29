<!-- A line-art request leaves the computer and becomes a VM in the rack.
     It is ambient: no corner glow, low opacity, and a soft fade before the cards. -->
<div class="pointer-events-none absolute inset-0 -z-10 overflow-hidden" aria-hidden="true">
	<div class="story-scene">
		<svg viewBox="0 0 760 280" preserveAspectRatio="xMidYMid meet" fill="none">
			<g class="story-line faint">
				<path d="M0 258H760" />
				<path d="M0 269H760" opacity="0.55" />
				<path d="M38 218H214M38 229H180" opacity="0.6" />
			</g>
			<g class="story-line">
				<rect x="48" y="150" width="116" height="72" rx="7" />
				<path d="M48 202H164" opacity="0.45" />
				<path d="M88 222H124M96 222V234H116V222M76 234H136" />
				<path d="M64 170H100M64 182H122M64 194H88" opacity="0.28" />
				<circle cx="151" cy="176" r="3" class="story-fill accent" />
				<path d="M168 166C300 66 500 62 590 86L590 126" opacity="0.55" />
				<rect x="590" y="18" width="126" height="238" rx="10" />
				<path d="M590 64H716M590 108H716M590 152H716M590 196H716" opacity="0.48" />
				<circle cx="610" cy="42" r="2.5" class="story-fill accent" />
				<path d="M628 42H690" opacity="0.23" />
				<circle cx="610" cy="86" r="2.5" class="story-fill accent" />
				<path d="M628 86H690" opacity="0.23" />
				<circle cx="610" cy="130" r="2.5" class="story-fill accent" />
				<path d="M628 130H690" opacity="0.23" />
				<circle cx="610" cy="174" r="2.5" class="story-fill accent" />
				<path d="M628 174H690" opacity="0.23" />
				<circle cx="610" cy="218" r="2.5" class="story-fill accent" />
				<path d="M628 218H690" opacity="0.23" />
				<path d="M594 256V266M712 256V266" opacity="0.55" />
			</g>
			<path class="story-flow" d="M168 166C300 66 500 62 590 86L590 126" />
			<rect class="story-slot" x="600" y="111" width="106" height="33" rx="4" />
			<g class="story-vm">
				<rect x="626" y="118" width="40" height="18" rx="2" />
				<path class="vm-screen" d="M633 124H655M633 130H648" />
				<circle class="vm-core" cx="669" cy="127" r="2" />
			</g>
			<g class="story-file">
				<path d="M-8-10H3L8-5V10H-8Z" />
				<path d="M3-10V-5H8" />
				<path d="M-4 0H4M-4 4H2" opacity="0.65" />
				<animateMotion dur="11s" repeatCount="indefinite" calcMode="linear" keyPoints="0;1;1" keyTimes="0;0.68;1" path="M168 166C300 66 500 62 590 86L590 126" />
				<animate attributeName="opacity" dur="11s" repeatCount="indefinite" values="0;1;1;1;0;0" keyTimes="0;0.05;0.66;0.71;0.77;1" />
			</g>
		</svg>
	</div>
</div>

<style>
	.story-scene {
		position: absolute;
		top: 96px;
		left: clamp(10px, 4vw, 62px);
		right: clamp(10px, 4vw, 62px);
		height: clamp(235px, 22vw, 280px);
		opacity: 0.35;
		-webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 80%, transparent 100%);
		mask-image: linear-gradient(to bottom, #000 0%, #000 80%, transparent 100%);
	}
	.story-scene svg {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		overflow: visible;
		color: var(--muted-foreground-subtle);
	}
	.story-line {
		fill: none;
		stroke: currentColor;
		stroke-width: 1;
		vector-effect: non-scaling-stroke;
	}
	.story-line.faint {
		opacity: 0.32;
	}
	.story-fill {
		fill: currentColor;
		stroke: none;
	}
	.story-fill.accent {
		fill: var(--primary);
	}
	.story-flow {
		fill: none;
		stroke: var(--primary);
		stroke-width: 1.2;
		stroke-linecap: round;
		stroke-dasharray: 2 13;
		vector-effect: non-scaling-stroke;
		animation: story-dash 11s linear infinite;
	}
	.story-file {
		fill: var(--background);
		stroke: var(--primary);
		stroke-width: 1.25;
		stroke-linecap: round;
		stroke-linejoin: round;
		vector-effect: non-scaling-stroke;
	}
	.story-slot {
		fill: var(--primary);
		opacity: 0;
		animation: story-slot 11s ease-in-out infinite;
	}
	.story-vm {
		fill: var(--background);
		stroke: var(--primary);
		stroke-width: 1.1;
		stroke-linecap: round;
		stroke-linejoin: round;
		opacity: 0;
		transform-box: fill-box;
		transform-origin: center;
		animation: story-vm 11s ease-out infinite;
	}
	.story-vm .vm-core {
		fill: var(--primary);
		stroke: none;
	}
	.story-vm .vm-screen {
		fill: none;
		stroke: var(--primary);
		opacity: 0.7;
	}
	@keyframes story-dash {
		to {
			stroke-dashoffset: -120;
		}
	}
	@keyframes story-slot {
		0%,
		63% {
			opacity: 0;
		}
		68% {
			opacity: 0.16;
		}
		75%,
		91% {
			opacity: 0.07;
		}
		96%,
		100% {
			opacity: 0;
		}
	}
	@keyframes story-vm {
		0%,
		70% {
			opacity: 0;
			transform: scale(0.86);
		}
		76%,
		92% {
			opacity: 1;
			transform: scale(1);
		}
		97%,
		100% {
			opacity: 0;
			transform: scale(0.94);
		}
	}
	@media (max-width: 899px) {
		.story-scene {
			display: none;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.story-flow {
			animation: none;
		}
		.story-file {
			display: none;
		}
		.story-slot {
			opacity: 0.07;
			animation: none;
		}
		.story-vm {
			opacity: 1;
			animation: none;
			transform: none;
		}
	}
	:global(:root[data-motion-off]) .story-flow {
		animation: none !important;
	}
	:global(:root[data-motion-off]) .story-file {
		display: none;
	}
	:global(:root[data-motion-off]) .story-slot {
		opacity: 0.07 !important;
		animation: none !important;
	}
	:global(:root[data-motion-off]) .story-vm {
		opacity: 1 !important;
		animation: none !important;
		transform: none !important;
	}
</style>
