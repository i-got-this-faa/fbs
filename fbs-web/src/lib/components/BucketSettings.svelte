<script lang="ts">
	import { untrack } from 'svelte';
	import LoadingSpinner from '$lib/components/LoadingSpinner.svelte';
	import { getConnectionContext } from '$lib/stores/connection.svelte';
	import type { BucketObjectLockConfig, BucketVersioningStatus, S3Tag } from '$lib/types/api';

	const { bucketName }: { bucketName: string } = $props();
	const connection = getConnectionContext();

	let isLoading = $state(true);
	let error = $state<string | null>(null);
	let notice = $state<string | null>(null);

	let versioning = $state<BucketVersioningStatus>('');
	let savingVersioning = $state(false);

	let objectLock = $state<BucketObjectLockConfig>({ enabled: false });
	let lockDefaultMode = $state<'' | 'GOVERNANCE' | 'COMPLIANCE'>('');
	let lockPeriodUnit = $state<'days' | 'years'>('days');
	let lockPeriodValue = $state('');
	let savingObjectLock = $state(false);

	let tags = $state<S3Tag[]>([]);
	let newTagKey = $state('');
	let newTagValue = $state('');
	let savingTags = $state(false);

	let lifecycleXml = $state('');
	let hasLifecycle = $state(false);
	let savingLifecycle = $state(false);

	$effect(() => {
		const bucket = bucketName;
		untrack(() => {
			if (bucket) {
				void loadSettings(bucket);
			}
		});
	});

	async function loadSettings(bucket: string) {
		const client = connection.client;
		if (!client) return;
		isLoading = true;
		error = null;
		notice = null;
		try {
			const [ver, lock, bucketTags, lc] = await Promise.all([
				client.getBucketVersioning(bucket),
				client.getBucketObjectLock(bucket),
				client.getBucketTagging(bucket),
				client.getBucketLifecycleXml(bucket)
			]);
			versioning = ver;
			objectLock = lock;
			lockDefaultMode = lock.defaultMode ?? '';
			if (lock.defaultYears) {
				lockPeriodUnit = 'years';
				lockPeriodValue = String(lock.defaultYears);
			} else if (lock.defaultDays) {
				lockPeriodUnit = 'days';
				lockPeriodValue = String(lock.defaultDays);
			} else {
				lockPeriodUnit = 'days';
				lockPeriodValue = '';
			}
			tags = bucketTags;
			hasLifecycle = lc !== null;
			lifecycleXml = lc ?? '';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to load bucket settings';
		} finally {
			isLoading = false;
		}
	}

	async function updateVersioning(status: 'Enabled' | 'Suspended') {
		const client = connection.client;
		if (!client || savingVersioning) return;
		savingVersioning = true;
		error = null;
		notice = null;
		try {
			await client.putBucketVersioning(bucketName, status);
			versioning = status;
			notice = `Versioning ${status.toLowerCase()}.`;
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to update versioning';
		} finally {
			savingVersioning = false;
		}
	}

	async function saveObjectLock(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingObjectLock) return;
		savingObjectLock = true;
		error = null;
		notice = null;
		try {
			const cfg: BucketObjectLockConfig = { enabled: true };
			if (lockDefaultMode) {
				const parsed = Number.parseInt(lockPeriodValue, 10);
				if (!Number.isFinite(parsed) || parsed <= 0) {
					error = 'Retention period must be a positive number.';
					savingObjectLock = false;
					return;
				}
				cfg.defaultMode = lockDefaultMode;
				if (lockPeriodUnit === 'years') {
					cfg.defaultYears = parsed;
				} else {
					cfg.defaultDays = parsed;
				}
			}
			await client.putBucketObjectLock(bucketName, cfg);
			objectLock = cfg;
			notice = 'Object Lock saved.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save Object Lock';
		} finally {
			savingObjectLock = false;
		}
	}

	function addTag() {
		const key = newTagKey.trim();
		const value = newTagValue.trim();
		if (!key) return;
		if (tags.some((t) => t.key === key)) {
			error = `Tag "${key}" already exists.`;
			return;
		}
		error = null;
		tags = [...tags, { key, value }];
		newTagKey = '';
		newTagValue = '';
	}

	function removeTag(key: string) {
		tags = tags.filter((t) => t.key !== key);
	}

	async function saveTags() {
		const client = connection.client;
		if (!client || savingTags) return;
		savingTags = true;
		error = null;
		notice = null;
		try {
			await client.putBucketTagging(bucketName, tags);
			notice = tags.length === 0 ? 'Bucket tags cleared.' : 'Bucket tags saved.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save bucket tags';
		} finally {
			savingTags = false;
		}
	}

	async function saveLifecycle(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingLifecycle) return;
		savingLifecycle = true;
		error = null;
		notice = null;
		try {
			const trimmed = lifecycleXml.trim();
			if (!trimmed) {
				await client.deleteBucketLifecycle(bucketName);
				hasLifecycle = false;
				notice = 'Lifecycle configuration removed.';
			} else {
				await client.putBucketLifecycleXml(bucketName, trimmed);
				hasLifecycle = true;
				notice = 'Lifecycle configuration saved.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save lifecycle configuration';
		} finally {
			savingLifecycle = false;
		}
	}

	async function clearLifecycle() {
		const client = connection.client;
		if (!client || savingLifecycle) return;
		savingLifecycle = true;
		error = null;
		notice = null;
		try {
			await client.deleteBucketLifecycle(bucketName);
			lifecycleXml = '';
			hasLifecycle = false;
			notice = 'Lifecycle configuration removed.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to remove lifecycle configuration';
		} finally {
			savingLifecycle = false;
		}
	}
</script>

<div class="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto pr-1 pb-6">
	{#if isLoading}
		<LoadingSpinner label="Loading settings..." />
	{:else}
		{#if error}
			<p role="alert" class="text-sm text-danger-400">{error}</p>
		{/if}
		{#if notice}
			<p class="text-sm text-accent-400">{notice}</p>
		{/if}

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<div class="flex flex-wrap items-center justify-between gap-4">
				<div>
					<h2 class="text-sm font-semibold text-surface-100">Versioning</h2>
					<p
						class="mt-1 text-xs font-medium {versioning === 'Enabled'
							? 'text-accent-400'
							: 'text-surface-400'}"
					>
						{versioning || 'Unversioned'}
					</p>
				</div>
				<div class="flex items-center gap-2">
					{#if versioning !== 'Enabled'}
						<button
							type="button"
							disabled={savingVersioning}
							onclick={() => updateVersioning('Enabled')}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Enable
						</button>
					{/if}
					{#if versioning === 'Enabled'}
						<button
							type="button"
							disabled={savingVersioning || objectLock.enabled}
							onclick={() => updateVersioning('Suspended')}
							class="rounded-lg bg-surface-800 px-3.5 py-1.5 text-sm font-medium text-surface-200 transition-colors hover:bg-surface-700 disabled:opacity-50"
						>
							Suspend
						</button>
					{/if}
				</div>
			</div>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<div class="flex flex-wrap items-center justify-between gap-4">
				<div>
					<h2 class="text-sm font-semibold text-surface-100">Object Lock</h2>
					<p
						class="mt-1 text-xs font-medium {objectLock.enabled
							? 'text-accent-400'
							: 'text-surface-400'}"
					>
						{objectLock.enabled ? 'Enabled' : 'Disabled'}
					</p>
				</div>
			</div>

			<form onsubmit={saveObjectLock} class="mt-4 flex flex-wrap items-end gap-3">
				<label class="flex flex-col gap-1 text-xs text-surface-400">
					Default mode
					<select
						bind:value={lockDefaultMode}
						class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
					>
						<option value="">None</option>
						<option value="GOVERNANCE">GOVERNANCE</option>
						<option value="COMPLIANCE">COMPLIANCE</option>
					</select>
				</label>

				{#if lockDefaultMode}
					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Period
						<input
							type="number"
							min="1"
							bind:value={lockPeriodValue}
							placeholder="30"
							class="w-24 rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						/>
					</label>

					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Unit
						<select
							bind:value={lockPeriodUnit}
							class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						>
							<option value="days">Days</option>
							<option value="years">Years</option>
						</select>
					</label>
				{/if}

				<button
					type="submit"
					disabled={savingObjectLock || (!objectLock.enabled && versioning !== 'Enabled')}
					class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
				>
					{objectLock.enabled ? 'Save' : 'Enable'}
				</button>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<div class="flex items-center justify-between gap-4">
				<h2 class="text-sm font-semibold text-surface-100">Tags</h2>
				<button
					type="button"
					disabled={savingTags}
					onclick={saveTags}
					class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
				>
					Save tags
				</button>
			</div>

			{#if tags.length > 0}
				<div class="mt-3 divide-y divide-surface-800/60">
					{#each tags as tag (tag.key)}
						<div class="flex items-center justify-between gap-4 py-2 text-sm">
							<div class="flex min-w-0 items-baseline gap-3">
								<span class="font-mono text-surface-200">{tag.key}</span>
								<span class="truncate text-surface-400">{tag.value}</span>
							</div>
							<button
								type="button"
								onclick={() => removeTag(tag.key)}
								class="text-xs font-medium text-danger-400 hover:text-danger-300"
							>
								Remove
							</button>
						</div>
					{/each}
				</div>
			{/if}

			<div class="mt-3 flex flex-wrap items-center gap-2">
				<input
					type="text"
					bind:value={newTagKey}
					placeholder="Key"
					class="min-w-0 flex-1 rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
				/>
				<input
					type="text"
					bind:value={newTagValue}
					placeholder="Value"
					class="min-w-0 flex-1 rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
				/>
				<button
					type="button"
					onclick={addTag}
					class="rounded-lg bg-surface-800 px-3.5 py-1.5 text-sm font-medium text-surface-200 transition-colors hover:bg-surface-700"
				>
					Add
				</button>
			</div>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveLifecycle} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Lifecycle XML</h2>
					<div class="flex items-center gap-2">
						{#if hasLifecycle}
							<button
								type="button"
								disabled={savingLifecycle}
								onclick={clearLifecycle}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Delete
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingLifecycle}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>

				<textarea
					bind:value={lifecycleXml}
					rows={8}
					spellcheck={false}
					placeholder="<LifecycleConfiguration>...</LifecycleConfiguration>"
					class="w-full rounded-lg border border-surface-700 bg-surface-950 p-3 font-mono text-xs text-surface-200"
				></textarea>
			</form>
		</section>
	{/if}
</div>
