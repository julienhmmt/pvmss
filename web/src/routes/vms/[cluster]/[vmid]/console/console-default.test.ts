import { describe, it, expect } from 'vitest';

// Issue 06: the full page pulls websocket stores, so this harness exercises
// the default-mode contract in isolation.

const IMAGE_TAG = 'pvmss-image';
type ConsoleMode = 'graphical' | 'text';

function defaultModeForTags(tags: string[] | undefined, userSwitched: boolean): ConsoleMode {
	// Keep in sync with +page.svelte's mode seeding.
	if (!userSwitched && (tags ?? []).includes(IMAGE_TAG)) {
		return 'text';
	}

	return 'graphical';
}

describe('console default mode (issue 06)', () => {
	it('defaults to text for an image-born VM with the pvmss-image tag', () => {
		expect(defaultModeForTags(['pvmss', 'pvmss-image'], false)).toBe('text');
	});

	it('defaults to graphical for a non-image VM without the tag', () => {
		expect(defaultModeForTags(['pvmss'], false)).toBe('graphical');
	});

	it('defaults to graphical when tags are missing', () => {
		expect(defaultModeForTags(undefined, false)).toBe('graphical');
	});

	it('preserves the user manual switch even if the tag is present', () => {
		expect(defaultModeForTags(['pvmss', 'pvmss-image'], true)).toBe('graphical');
	});
});
