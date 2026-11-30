import { createContext } from 'svelte';
import type {
	BucketGrant,
	CreateBucketGrantRequest,
	UpdateBucketGrantRequest
} from '$lib/types/api';
import { getConnectionContext } from './connection.svelte';
import { getBucketsContext } from './buckets.svelte';
import { mergeGrants } from '$lib/utils/grants';

class GrantsStore {
	items = $state<BucketGrant[]>([]);
	myGrants = $state<BucketGrant[]>([]);
	isLoading = $state(false);
	error = $state<string | null>(null);

	private connection = getConnectionContext();
	private buckets = getBucketsContext();
	private loadGeneration = 0;
	private currentBucket = '';

	async load(bucket: string): Promise<void> {
		const client = this.connection.client;
		if (!client) return;

		const generation = ++this.loadGeneration;
		this.currentBucket = bucket;
		this.isLoading = true;
		this.error = null;

		try {
			const items = await client.listBucketGrants(bucket);
			if (generation === this.loadGeneration && this.connection.client === client) {
				this.items = items;
			}
		} catch (err) {
			if (generation === this.loadGeneration && this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to load grants';
			}
		} finally {
			if (generation === this.loadGeneration && this.connection.client === client) {
				this.isLoading = false;
			}
		}
	}

	async loadMyGrants(): Promise<void> {
		const client = this.connection.client;
		if (!client) return;

		this.isLoading = true;
		this.error = null;

		try {
			const grants = await client.listMyGrants();
			if (this.connection.client === client) {
				this.myGrants = grants;
			}
		} catch (err) {
			if (this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to load my grants';
			}
		} finally {
			if (this.connection.client === client) {
				this.isLoading = false;
			}
		}
	}

	async create(bucket: string, req: CreateBucketGrantRequest): Promise<boolean> {
		const client = this.connection.client;
		if (!client) return false;

		this.error = null;
		try {
			const created = await client.createBucketGrants(bucket, req);
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.items = mergeGrants(this.items, created);
			}
			return true;
		} catch (err) {
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to create grants';
			}
			return false;
		}
	}

	async update(bucket: string, id: string, req: UpdateBucketGrantRequest): Promise<boolean> {
		const client = this.connection.client;
		if (!client) return false;

		this.error = null;
		try {
			const updated = await client.updateBucketGrant(bucket, id, req);
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.items = this.items.map((item) => (item.id === id ? updated : item));
			}
			return true;
		} catch (err) {
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to update grant';
			}
			return false;
		}
	}

	async remove(bucket: string, id: string): Promise<boolean> {
		const client = this.connection.client;
		if (!client) return false;

		this.error = null;
		try {
			await client.deleteBucketGrant(bucket, id);
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.items = this.items.filter((item) => item.id !== id);
			}
			return true;
		} catch (err) {
			if (this.currentBucket === bucket && this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to delete grant';
			}
			return false;
		}
	}

	async transferOwnership(bucket: string, newOwnerUserId: string): Promise<boolean> {
		const client = this.connection.client;
		if (!client) return false;

		this.error = null;
		try {
			const updatedBucket = await client.transferBucketOwnership(bucket, newOwnerUserId);
			if (this.connection.client === client) {
				if (this.buckets.selected?.name === bucket) {
					this.buckets.selected = updatedBucket;
				}
				this.buckets.items = this.buckets.items.map((b) => (b.name === bucket ? updatedBucket : b));
			}
			return true;
		} catch (err) {
			if (this.connection.client === client) {
				this.error = err instanceof Error ? err.message : 'Failed to transfer bucket ownership';
			}
			return false;
		}
	}
}

const [internalGetGrants, setInternalGrants] = createContext<GrantsStore>();

export function getGrantsContext(): GrantsStore {
	const ctx = internalGetGrants();
	if (!ctx) throw new Error('GrantsStore not found — ensure setGrantsContext() was called');
	return ctx;
}

export function setGrantsContext(): GrantsStore {
	const store = new GrantsStore();
	setInternalGrants(store);
	return store;
}
