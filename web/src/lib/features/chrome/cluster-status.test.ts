import { beforeAll, describe, expect, it } from 'vitest';
import { setLocale } from '#lib/paraglide/runtime.js';
import { STATUS_DOT, statusWord } from './cluster-status';

beforeAll(() => setLocale('en', { reload: false }));

describe('cluster status', () => {
	it.each([
		{ severity: 'none', word: 'Healthy', dot: 'bg-success' },
		{ severity: 'info', word: 'Healthy', dot: 'bg-success' },
		{ severity: 'degraded', word: 'Degraded', dot: 'bg-warning' },
		{ severity: 'unhealthy', word: 'Unavailable', dot: 'bg-destructive' },
		{ severity: 'unknown', word: 'Status unknown', dot: 'bg-muted-foreground-subtle' }
	] as const)('maps $severity to a word and a dot', ({ severity, word, dot }) => {
		expect(statusWord(severity)).toBe(word);
		expect(STATUS_DOT[severity]).toBe(dot);
	});
});
