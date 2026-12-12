import { getContext, setContext } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';

// The tray removes terminal tasks. Keep failed creations visible until
// the VM is cleared or the page reloads.
export type TaskOutcome = 'failed';

const key = (cluster: string, vmid: number): string => `${cluster}:${vmid}`;

export class TaskOutcomeLedger {
	#entries = new SvelteMap<string, TaskOutcome>();

	get(cluster: string, vmid: number): TaskOutcome | undefined {
		return this.#entries.get(key(cluster, vmid));
	}

	record(cluster: string, vmid: number, outcome: TaskOutcome): void {
		this.#entries.set(key(cluster, vmid), outcome);
	}

	clear(cluster: string, vmid: number): void {
		this.#entries.delete(key(cluster, vmid));
	}
}

const TASK_OUTCOME_LEDGER_CONTEXT_KEY = Symbol('task-outcome-ledger');

/** Called once, by the app shell layout (alongside the task tray). */
export function setTaskOutcomeLedgerContext(): TaskOutcomeLedger {
	const ledger = new TaskOutcomeLedger();
	setContext(TASK_OUTCOME_LEDGER_CONTEXT_KEY, ledger);
	return ledger;
}

export function getTaskOutcomeLedgerContext(): TaskOutcomeLedger {
	return getContext<TaskOutcomeLedger>(TASK_OUTCOME_LEDGER_CONTEXT_KEY);
}
