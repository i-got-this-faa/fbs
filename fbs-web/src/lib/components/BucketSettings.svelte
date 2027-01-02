<script lang="ts">
	import { untrack } from 'svelte';
	import LoadingSpinner from '$lib/components/LoadingSpinner.svelte';
	import { getConnectionContext } from '$lib/stores/connection.svelte';
	import type {
		BucketObjectLockConfig,
		BucketVersioningStatus,
		PublicAccessBlockConfig,
		S3Tag
	} from '$lib/types/api';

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

	let pab = $state<PublicAccessBlockConfig>({
		blockPublicAcls: false,
		ignorePublicAcls: false,
		blockPublicPolicy: false,
		restrictPublicBuckets: false
	});
	let savingPab = $state(false);

	let ownership = $state<'BucketOwnerEnforced' | 'BucketOwnerPreferred' | 'ObjectWriter'>(
		'BucketOwnerEnforced'
	);
	let savingOwnership = $state(false);

	let policyJson = $state('');
	let hasPolicy = $state(false);
	let savingPolicy = $state(false);

	let corsXml = $state('');
	let hasCors = $state(false);
	let savingCors = $state(false);

	let encryptionAlgorithm = $state<string | null>(null);
	let savingEncryption = $state(false);

	let websiteIndex = $state('');
	let websiteError = $state('');
	let hasWebsite = $state(false);
	let savingWebsite = $state(false);

	let logTargetBucket = $state('');
	let logTargetPrefix = $state('');
	let hasLogging = $state(false);
	let savingLogging = $state(false);

	let notificationXml = $state('');
	let hasNotification = $state(false);
	let savingNotification = $state(false);

	let replicationXml = $state('');
	let hasReplication = $state(false);
	let savingReplication = $state(false);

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
			const [
				ver,
				lock,
				bucketTags,
				lc,
				loadedPab,
				loadedOwn,
				loadedPolicy,
				loadedCors,
				loadedEnc,
				loadedWeb,
				loadedLog,
				loadedNotif,
				loadedRepl
			] = await Promise.all([
				client.getBucketVersioning(bucket),
				client.getBucketObjectLock(bucket),
				client.getBucketTagging(bucket),
				client.getBucketLifecycleXml(bucket),
				client.getPublicAccessBlock(bucket),
				client.getBucketOwnershipControls(bucket),
				client.getBucketPolicy(bucket),
				client.getBucketCorsXml(bucket),
				client.getBucketEncryption(bucket),
				client.getBucketWebsite(bucket),
				client.getBucketLogging(bucket),
				client.getBucketNotificationXml(bucket),
				client.getBucketReplicationXml(bucket)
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
			pab = loadedPab;
			ownership = loadedOwn || 'BucketOwnerEnforced';
			hasPolicy = loadedPolicy !== null;
			policyJson = loadedPolicy ?? '';
			hasCors = loadedCors !== null;
			corsXml = loadedCors ?? '';
			encryptionAlgorithm = loadedEnc;
			hasWebsite = loadedWeb !== null;
			websiteIndex = loadedWeb?.indexDocumentSuffix ?? '';
			websiteError = loadedWeb?.errorDocumentKey ?? '';
			hasLogging = loadedLog !== null;
			logTargetBucket = loadedLog?.targetBucket ?? '';
			logTargetPrefix = loadedLog?.targetPrefix ?? '';
			hasNotification = loadedNotif !== null;
			notificationXml = loadedNotif ?? '';
			hasReplication = loadedRepl !== null;
			replicationXml = loadedRepl ?? '';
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

	async function savePublicAccessBlock(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingPab) return;
		savingPab = true;
		error = null;
		notice = null;
		try {
			await client.putPublicAccessBlock(bucketName, pab);
			notice = 'Public access block saved.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save public access block';
		} finally {
			savingPab = false;
		}
	}

	async function saveOwnership(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingOwnership) return;
		savingOwnership = true;
		error = null;
		notice = null;
		try {
			await client.putBucketOwnershipControls(bucketName, ownership);
			notice = 'Object ownership saved.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save object ownership';
		} finally {
			savingOwnership = false;
		}
	}

	async function savePolicy(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingPolicy) return;
		savingPolicy = true;
		error = null;
		notice = null;
		try {
			const trimmed = policyJson.trim();
			if (!trimmed) {
				await client.deleteBucketPolicy(bucketName);
				hasPolicy = false;
				notice = 'Bucket policy removed.';
			} else {
				await client.putBucketPolicy(bucketName, trimmed);
				hasPolicy = true;
				notice = 'Bucket policy saved.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save bucket policy';
		} finally {
			savingPolicy = false;
		}
	}

	async function clearPolicy() {
		const client = connection.client;
		if (!client || savingPolicy) return;
		savingPolicy = true;
		error = null;
		notice = null;
		try {
			await client.deleteBucketPolicy(bucketName);
			policyJson = '';
			hasPolicy = false;
			notice = 'Bucket policy removed.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to remove bucket policy';
		} finally {
			savingPolicy = false;
		}
	}

	async function saveCors(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingCors) return;
		savingCors = true;
		error = null;
		notice = null;
		try {
			const trimmed = corsXml.trim();
			if (!trimmed) {
				await client.deleteBucketCors(bucketName);
				hasCors = false;
				notice = 'CORS configuration removed.';
			} else {
				await client.putBucketCorsXml(bucketName, trimmed);
				hasCors = true;
				notice = 'CORS configuration saved.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save CORS configuration';
		} finally {
			savingCors = false;
		}
	}

	async function clearCors() {
		const client = connection.client;
		if (!client || savingCors) return;
		savingCors = true;
		error = null;
		notice = null;
		try {
			await client.deleteBucketCors(bucketName);
			corsXml = '';
			hasCors = false;
			notice = 'CORS configuration removed.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to remove CORS configuration';
		} finally {
			savingCors = false;
		}
	}

	async function toggleEncryption(enable: boolean) {
		const client = connection.client;
		if (!client || savingEncryption) return;
		savingEncryption = true;
		error = null;
		notice = null;
		try {
			if (enable) {
				await client.putBucketEncryption(bucketName, 'AES256');
				encryptionAlgorithm = 'AES256';
				notice = 'Default AES256 encryption enabled.';
			} else {
				await client.deleteBucketEncryption(bucketName);
				encryptionAlgorithm = null;
				notice = 'Default encryption disabled.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to update encryption';
		} finally {
			savingEncryption = false;
		}
	}

	async function saveWebsite(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingWebsite) return;
		const suffix = websiteIndex.trim();
		if (!suffix) {
			error = 'Index document suffix is required.';
			return;
		}
		savingWebsite = true;
		error = null;
		notice = null;
		try {
			await client.putBucketWebsite(bucketName, {
				indexDocumentSuffix: suffix,
				errorDocumentKey: websiteError.trim() || undefined
			});
			hasWebsite = true;
			notice = 'Static website hosting saved.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save website hosting';
		} finally {
			savingWebsite = false;
		}
	}

	async function clearWebsite() {
		const client = connection.client;
		if (!client || savingWebsite) return;
		savingWebsite = true;
		error = null;
		notice = null;
		try {
			await client.deleteBucketWebsite(bucketName);
			websiteIndex = '';
			websiteError = '';
			hasWebsite = false;
			notice = 'Static website hosting disabled.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to disable website hosting';
		} finally {
			savingWebsite = false;
		}
	}

	async function saveLogging(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingLogging) return;
		const target = logTargetBucket.trim();
		savingLogging = true;
		error = null;
		notice = null;
		try {
			if (!target) {
				await client.putBucketLogging(bucketName, null);
				hasLogging = false;
				notice = 'Access logging disabled.';
			} else {
				await client.putBucketLogging(bucketName, {
					targetBucket: target,
					targetPrefix: logTargetPrefix
				});
				hasLogging = true;
				notice = 'Access logging saved.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save access logging';
		} finally {
			savingLogging = false;
		}
	}

	async function clearLogging() {
		const client = connection.client;
		if (!client || savingLogging) return;
		savingLogging = true;
		error = null;
		notice = null;
		try {
			await client.putBucketLogging(bucketName, null);
			logTargetBucket = '';
			logTargetPrefix = '';
			hasLogging = false;
			notice = 'Access logging disabled.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to disable access logging';
		} finally {
			savingLogging = false;
		}
	}

	async function saveNotification(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingNotification) return;
		savingNotification = true;
		error = null;
		notice = null;
		try {
			const trimmed = notificationXml.trim();
			await client.putBucketNotificationXml(bucketName, trimmed);
			hasNotification = trimmed.length > 0;
			notice = hasNotification ? 'Notifications saved.' : 'Notifications cleared.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save notifications';
		} finally {
			savingNotification = false;
		}
	}

	async function clearNotification() {
		const client = connection.client;
		if (!client || savingNotification) return;
		savingNotification = true;
		error = null;
		notice = null;
		try {
			await client.putBucketNotificationXml(bucketName, '');
			notificationXml = '';
			hasNotification = false;
			notice = 'Notifications cleared.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to clear notifications';
		} finally {
			savingNotification = false;
		}
	}

	async function saveReplication(event: Event) {
		event.preventDefault();
		const client = connection.client;
		if (!client || savingReplication) return;
		savingReplication = true;
		error = null;
		notice = null;
		try {
			const trimmed = replicationXml.trim();
			if (!trimmed) {
				await client.deleteBucketReplication(bucketName);
				hasReplication = false;
				notice = 'Replication configuration removed.';
			} else {
				await client.putBucketReplicationXml(bucketName, trimmed);
				hasReplication = true;
				notice = 'Replication configuration saved.';
			}
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to save replication configuration';
		} finally {
			savingReplication = false;
		}
	}

	async function clearReplication() {
		const client = connection.client;
		if (!client || savingReplication) return;
		savingReplication = true;
		error = null;
		notice = null;
		try {
			await client.deleteBucketReplication(bucketName);
			replicationXml = '';
			hasReplication = false;
			notice = 'Replication configuration removed.';
		} catch (err) {
			error = err instanceof Error ? err.message : 'Failed to remove replication configuration';
		} finally {
			savingReplication = false;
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

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={savePublicAccessBlock} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Public Access Block</h2>
					<button
						type="submit"
						disabled={savingPab}
						class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
					>
						Save
					</button>
				</div>
				<div class="grid gap-2 text-sm text-surface-300 sm:grid-cols-2">
					<label class="flex items-center gap-2">
						<input type="checkbox" bind:checked={pab.blockPublicAcls} />
						Block public ACLs
					</label>
					<label class="flex items-center gap-2">
						<input type="checkbox" bind:checked={pab.ignorePublicAcls} />
						Ignore public ACLs
					</label>
					<label class="flex items-center gap-2">
						<input type="checkbox" bind:checked={pab.blockPublicPolicy} />
						Block public policy
					</label>
					<label class="flex items-center gap-2">
						<input type="checkbox" bind:checked={pab.restrictPublicBuckets} />
						Restrict public buckets
					</label>
				</div>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveOwnership} class="flex flex-wrap items-center justify-between gap-4">
				<h2 class="text-sm font-semibold text-surface-100">Object Ownership</h2>
				<div class="flex flex-wrap items-center gap-2">
					<select
						bind:value={ownership}
						class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
					>
						<option value="BucketOwnerEnforced">BucketOwnerEnforced (ACLs disabled)</option>
						<option value="BucketOwnerPreferred">BucketOwnerPreferred</option>
						<option value="ObjectWriter">ObjectWriter</option>
					</select>
					<button
						type="submit"
						disabled={savingOwnership}
						class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
					>
						Save
					</button>
				</div>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={savePolicy} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Bucket Policy JSON</h2>
					<div class="flex items-center gap-2">
						{#if hasPolicy}
							<button
								type="button"
								disabled={savingPolicy}
								onclick={clearPolicy}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Delete
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingPolicy}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<textarea
					bind:value={policyJson}
					rows={8}
					spellcheck={false}
					placeholder="&#123;&quot;Version&quot;:&quot;2012-10-17&quot;,&quot;Statement&quot;:[]&#125;"
					class="w-full rounded-lg border border-surface-700 bg-surface-950 p-3 font-mono text-xs text-surface-200"
				></textarea>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveCors} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">CORS XML</h2>
					<div class="flex items-center gap-2">
						{#if hasCors}
							<button
								type="button"
								disabled={savingCors}
								onclick={clearCors}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Delete
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingCors}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<textarea
					bind:value={corsXml}
					rows={6}
					spellcheck={false}
					placeholder="<CORSConfiguration>...</CORSConfiguration>"
					class="w-full rounded-lg border border-surface-700 bg-surface-950 p-3 font-mono text-xs text-surface-200"
				></textarea>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<div class="flex flex-wrap items-center justify-between gap-4">
				<div>
					<h2 class="text-sm font-semibold text-surface-100">Default Encryption</h2>
					<p
						class="mt-1 text-xs font-medium {encryptionAlgorithm
							? 'text-accent-400'
							: 'text-surface-400'}"
					>
						{encryptionAlgorithm ?? 'Disabled'}
					</p>
				</div>
				<div class="flex items-center gap-2">
					{#if encryptionAlgorithm}
						<button
							type="button"
							disabled={savingEncryption}
							onclick={() => toggleEncryption(false)}
							class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
						>
							Disable
						</button>
					{:else}
						<button
							type="button"
							disabled={savingEncryption}
							onclick={() => toggleEncryption(true)}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Enable AES256
						</button>
					{/if}
				</div>
			</div>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveWebsite} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Static Website Hosting</h2>
					<div class="flex items-center gap-2">
						{#if hasWebsite}
							<button
								type="button"
								disabled={savingWebsite}
								onclick={clearWebsite}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Disable
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingWebsite}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<div class="grid gap-3 sm:grid-cols-2">
					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Index document
						<input
							type="text"
							bind:value={websiteIndex}
							placeholder="index.html"
							class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						/>
					</label>
					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Error document
						<input
							type="text"
							bind:value={websiteError}
							placeholder="404.html"
							class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						/>
					</label>
				</div>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveLogging} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Server Access Logging</h2>
					<div class="flex items-center gap-2">
						{#if hasLogging}
							<button
								type="button"
								disabled={savingLogging}
								onclick={clearLogging}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Disable
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingLogging}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<div class="grid gap-3 sm:grid-cols-2">
					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Target bucket
						<input
							type="text"
							bind:value={logTargetBucket}
							placeholder="logs"
							class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						/>
					</label>
					<label class="flex flex-col gap-1 text-xs text-surface-400">
						Target prefix
						<input
							type="text"
							bind:value={logTargetPrefix}
							placeholder="access/"
							class="rounded-lg border border-surface-700 bg-surface-950 px-3 py-1.5 text-sm text-surface-100"
						/>
					</label>
				</div>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveNotification} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Event Notifications XML</h2>
					<div class="flex items-center gap-2">
						{#if hasNotification}
							<button
								type="button"
								disabled={savingNotification}
								onclick={clearNotification}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Delete
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingNotification}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<textarea
					bind:value={notificationXml}
					rows={6}
					spellcheck={false}
					placeholder="<NotificationConfiguration>...</NotificationConfiguration>"
					class="w-full rounded-lg border border-surface-700 bg-surface-950 p-3 font-mono text-xs text-surface-200"
				></textarea>
			</form>
		</section>

		<section class="rounded-xl border border-surface-800 bg-surface-900/60 p-5">
			<form onsubmit={saveReplication} class="flex flex-col gap-3">
				<div class="flex flex-wrap items-center justify-between gap-4">
					<h2 class="text-sm font-semibold text-surface-100">Replication XML</h2>
					<div class="flex items-center gap-2">
						{#if hasReplication}
							<button
								type="button"
								disabled={savingReplication}
								onclick={clearReplication}
								class="rounded-lg bg-danger-500/15 px-3.5 py-1.5 text-sm font-medium text-danger-400 transition-colors hover:bg-danger-500/25 disabled:opacity-50"
							>
								Delete
							</button>
						{/if}
						<button
							type="submit"
							disabled={savingReplication}
							class="rounded-lg bg-accent-500/15 px-3.5 py-1.5 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25 disabled:opacity-50"
						>
							Save
						</button>
					</div>
				</div>
				<textarea
					bind:value={replicationXml}
					rows={6}
					spellcheck={false}
					placeholder="<ReplicationConfiguration>...</ReplicationConfiguration>"
					class="w-full rounded-lg border border-surface-700 bg-surface-950 p-3 font-mono text-xs text-surface-200"
				></textarea>
			</form>
		</section>
	{/if}
</div>
