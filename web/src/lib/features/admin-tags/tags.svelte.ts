import { get, post, put, del, ApiRequestError } from '#lib/shared/api/client.js';
import { AdminClusterStore } from '#lib/shared/admin-cluster.svelte.js';
import { setContext, getContext } from 'svelte';
import { m } from '#lib/paraglide/messages.js';

export interface AdminTag {
	name: string;
	color: string;
	vmCount: number;
	protected: boolean;
}

/**
 * AdminTagsStore manages the CRUD state for catalog tags. API responses are
 * $state.raw - they are API data, not form edits.
 */
export class AdminTagsStore extends AdminClusterStore {
	tags = $state.raw<AdminTag[]>([]);
	saving = $state.raw(false);
	saveError = $state.raw<string | null>(null);
	cluster = $state('default');

	search = $state('');
	sortBy: 'name' | 'vmCount' = $state('name');
	sortDir: 'asc' | 'desc' = $state('asc');

	filteredTags = $derived(
		sortTags(
			this.tags.filter((t) => {
				if (this.search && !t.name.toLowerCase().includes(this.search.toLowerCase())) return false;
				return true;
			}),
			this.sortBy,
			this.sortDir
		)
	);

	setSort(column: 'name' | 'vmCount'): void {
		if (this.sortBy === column) {
			this.sortDir = this.sortDir === 'asc' ? 'desc' : 'asc';
		} else {
			this.sortBy = column;
			this.sortDir = 'asc';
		}
	}

	resetFilters(): void {
		this.search = '';
		this.sortBy = 'name';
		this.sortDir = 'asc';
	}

	async load(): Promise<void> {
		await this.loadForCluster(
			m['admin.tags.loadError'],
			(cluster) => get<AdminTag[]>(`/api/v1/admin/tags?cluster=${cluster}`),
			(tags) => {
				this.tags = tags;
			}
		);
	}

	async create(name: string, color: string): Promise<boolean> {
		this.saving = true;
		this.saveError = null;
		try {
			const created = await post<AdminTag>('/api/v1/admin/tags', {
				cluster: this.cluster, name, color
			});
			this.tags = [...this.tags, created];
			return true;
		} catch (err) {
			this.saveError = err instanceof ApiRequestError ? err.message : m['admin.tags.createError']();
			return false;
		} finally {
			this.saving = false;
		}
	}

	async updateColor(name: string, color: string): Promise<boolean> {
		this.saving = true;
		this.saveError = null;
		try {
			const updated = await put<AdminTag>(`/api/v1/admin/tags/${name}/color`, {
				cluster: this.cluster, color
			});
			this.tags = this.tags.map((t) => (t.name === name ? { ...updated, vmCount: t.vmCount } : t));
			return true;
		} catch (err) {
			this.saveError = err instanceof ApiRequestError ? err.message : m['admin.tags.updateColorError']();
			return false;
		} finally {
			this.saving = false;
		}
	}

	async remove(name: string): Promise<boolean> {
		this.saving = true;
		this.saveError = null;
		try {
			await del<{ status: string }>(`/api/v1/admin/tags/${name}?cluster=${encodeURIComponent(this.cluster)}`);
			this.tags = this.tags.filter((t) => t.name !== name);
			return true;
		} catch (err) {
			this.saveError = err instanceof ApiRequestError ? err.message : m['admin.tags.deleteError']();
			return false;
		} finally {
			this.saving = false;
		}
	}
}

type TagSortColumn = 'name' | 'vmCount';

function sortTags(tags: AdminTag[], sortBy: TagSortColumn, dir: 'asc' | 'desc'): AdminTag[] {
	const sorted = [...tags].sort((a, b) => {
		let cmp = 0;
		switch (sortBy) {
			case 'name':
				cmp = a.name.localeCompare(b.name);
				break;
			case 'vmCount':
				cmp = a.vmCount - b.vmCount || a.name.localeCompare(b.name);
				break;
		}
		return cmp;
	});
	return dir === 'asc' ? sorted : sorted.reverse();
}

const TAGS_CONTEXT_KEY = Symbol('admin-tags');

export function setAdminTagsContext(): AdminTagsStore {
	const store = new AdminTagsStore();
	setContext(TAGS_CONTEXT_KEY, store);
	return store;
}

export function getAdminTagsContext(): AdminTagsStore {
	return getContext<AdminTagsStore>(TAGS_CONTEXT_KEY);
}
