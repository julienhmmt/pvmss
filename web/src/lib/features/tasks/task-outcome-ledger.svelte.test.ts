import { describe, it, expect } from 'vitest';
import { TaskOutcomeLedger } from './task-outcome-ledger.svelte';

describe('TaskOutcomeLedger', () => {
	it('records and reads outcomes by cluster + vmid', () => {
		const ledger = new TaskOutcomeLedger();
		ledger.record('default', 100, 'failed');
		expect(ledger.get('default', 100)).toBe('failed');
	});

	it('accepts repeated reports of the same failure', () => {
		const ledger = new TaskOutcomeLedger();
		ledger.record('default', 100, 'failed');
		ledger.record('default', 100, 'failed');
		expect(ledger.get('default', 100)).toBe('failed');
	});

	it('returns undefined for an unrecorded VM', () => {
		const ledger = new TaskOutcomeLedger();
		expect(ledger.get('default', 999)).toBeUndefined();
	});

	it('clears a recorded outcome (idempotent)', () => {
		const ledger = new TaskOutcomeLedger();
		ledger.record('default', 100, 'failed');
		ledger.clear('default', 100);
		expect(ledger.get('default', 100)).toBeUndefined();
		// clearing a missing entry is a no-op
		ledger.clear('default', 100);
		expect(ledger.get('default', 100)).toBeUndefined();
	});

	it('isolates outcomes by cluster', () => {
		const ledger = new TaskOutcomeLedger();
		ledger.record('default', 100, 'failed');
		ledger.record('staging', 100, 'failed');
		ledger.clear('default', 100);
		expect(ledger.get('default', 100)).toBeUndefined();
		expect(ledger.get('staging', 100)).toBe('failed');
	});
});
