<script lang="ts">
	import { untrack } from 'svelte';
	import Modal from '$lib/components/Modal.svelte';
	import LoadingSpinner from '$lib/components/LoadingSpinner.svelte';
	import FileTypeIcon from '$lib/components/FileTypeIcon.svelte';
	import { getConnectionContext } from '$lib/stores/connection.svelte';
	import type { ObjectMetadata, ObjectVersionItem, S3Tag } from '$lib/types/api';
	import { formatBytes, formatDate, contentTypeIconName } from '$lib/utils/format';

	interface Props {
		open: boolean;
		metadata: ObjectMetadata | null;
		isLoading: boolean;
		onclose: () => void;
		onshare: () => void;
	}

	const { open, metadata, isLoading, onclose, onshare }: Props = $props();
	const connection = getConnectionContext();

	let tags = $state<S3Tag[]>([]);
	let versions = $state<ObjectVersionItem[]>([]);
	let newTagKey = $state('');
	let newTagValue = $state('');
	let savingTags = $state(false);
	let legalHold = $state<'ON' | 'OFF' | undefined>(undefined);
	let savingHold = $state(false);
	let actionError = $state<string | null>(null);

	$effect(() => {
		const meta = metadata;
		const isOpen = open;
		untrack(() => {
			actionError = null;
			tags = [];
			versions = [];
			newTagKey = '';
			newTagValue = '';
			legalHold = meta?.objectLockLegalHold;
			if (isOpen && meta && connection.client) {
				void connection.client
					.getObjectTagging(meta.bucketName, meta.key, meta.versionId)
					.then((loaded) => {
						tags = loaded;
					})
					.catch(() => {
						tags = [];
					});
				void connection.client
					.listObjectVersions(meta.bucketName, meta.key)
					.then((loaded) => {
						versions = loaded.filter((v) => v.key === meta.key);
					})
					.catch(() => {
						versions = [];
					});
			}
		});
	});

	async function saveTags(next: S3Tag[]) {
		const client = connection.client;
		if (!client || !metadata || savingTags) return;
		savingTags = true;
		actionError = null;
		try {
			await client.putObjectTagging(metadata.bucketName, metadata.key, next, metadata.versionId);
			tags = next;
		} catch (err) {
			actionError = err instanceof Error ? err.message : 'Failed to update tags';
		} finally {
			savingTags = false;
		}
	}

	function addTag() {
		const key = newTagKey.trim();
		const value = newTagValue.trim();
		if (!key) return;
		if (tags.some((t) => t.key === key)) {
			actionError = `Tag "${key}" already exists.`;
			return;
		}
		const next = [...tags, { key, value }];
		newTagKey = '';
		newTagValue = '';
		void saveTags(next);
	}

	function removeTag(key: string) {
		void saveTags(tags.filter((t) => t.key !== key));
	}

	async function toggleLegalHold() {
		const client = connection.client;
		if (!client || !metadata || savingHold) return;
		const next: 'ON' | 'OFF' = legalHold === 'ON' ? 'OFF' : 'ON';
		savingHold = true;
		actionError = null;
		try {
			await client.putObjectLegalHold(metadata.bucketName, metadata.key, next, metadata.versionId);
			legalHold = next;
		} catch (err) {
			actionError = err instanceof Error ? err.message : 'Failed to update legal hold';
		} finally {
			savingHold = false;
		}
	}

	const checksumRows = $derived.by(() => {
		const cs = metadata?.checksums;
		if (!cs) return [];
		return [
			{ label: 'CRC32', value: cs.crc32 },
			{ label: 'CRC32C', value: cs.crc32c },
			{ label: 'CRC64-NVME', value: cs.crc64nvme },
			{ label: 'SHA-1', value: cs.sha1 },
			{ label: 'SHA-256', value: cs.sha256 }
		].filter((row): row is { label: string; value: string } => Boolean(row.value));
	});

	const userMetaRows = $derived(
		metadata?.userMetadata ? Object.entries(metadata.userMetadata) : []
	);
</script>

<Modal {open} title="Object Details" {onclose}>
	{#if isLoading}
		<LoadingSpinner label="Loading metadata..." />
	{:else if metadata}
		{#if actionError}
			<p role="alert" class="mb-3 text-xs text-danger-400">{actionError}</p>
		{/if}
		<dl class="divide-y divide-surface-800/50">
			<div class="py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Key</dt>
				<dd class="mt-1 text-sm break-all text-surface-200">{metadata.key}</dd>
			</div>

			<div class="flex items-baseline justify-between gap-4 py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Bucket</dt>
				<dd class="text-sm text-surface-200">{metadata.bucketName}</dd>
			</div>

			{#if metadata.versionId}
				<div class="py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Version ID</dt>
					<dd class="mt-1 font-mono text-xs break-all text-surface-200">{metadata.versionId}</dd>
				</div>
			{/if}

			<div class="flex items-baseline justify-between gap-4 py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Size</dt>
				<dd class="text-sm text-surface-200">{formatBytes(metadata.size)}</dd>
			</div>

			<div class="flex items-center justify-between gap-4 py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Content Type</dt>
				<dd class="flex items-center gap-2 text-sm text-surface-200">
					<FileTypeIcon type={contentTypeIconName(metadata.contentType)} size={16} />
					{metadata.contentType}
				</dd>
			</div>

			{#if metadata.storageClass}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						Storage Class
					</dt>
					<dd class="font-mono text-sm text-surface-200">{metadata.storageClass}</dd>
				</div>
			{/if}

			{#if metadata.serverSideEncryption || metadata.sseCustomerAlgorithm}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Encryption</dt>
					<dd class="font-mono text-sm text-surface-200">
						{metadata.sseCustomerAlgorithm
							? `SSE-C (${metadata.sseCustomerAlgorithm})`
							: metadata.serverSideEncryption}
					</dd>
				</div>
			{/if}

			{#if metadata.replicationStatus}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Replication</dt>
					<dd class="font-mono text-sm text-surface-200">{metadata.replicationStatus}</dd>
				</div>
			{/if}

			{#if metadata.objectLockMode && metadata.objectLockRetainUntilDate}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Retention</dt>
					<dd class="font-mono text-xs text-surface-200">
						{metadata.objectLockMode} until {formatDate(metadata.objectLockRetainUntilDate)}
					</dd>
				</div>
			{/if}

			{#if legalHold !== undefined || metadata.objectLockMode}
				<div class="flex items-center justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Legal Hold</dt>
					<dd class="flex items-center gap-3 text-sm">
						<span
							class="font-mono text-xs {legalHold === 'ON'
								? 'text-accent-400'
								: 'text-surface-400'}"
						>
							{legalHold ?? 'OFF'}
						</span>
						<button
							type="button"
							disabled={savingHold}
							onclick={toggleLegalHold}
							class="text-xs font-medium text-accent-400 hover:text-accent-300 disabled:opacity-50"
						>
							{legalHold === 'ON' ? 'Disable' : 'Enable'}
						</button>
					</dd>
				</div>
			{/if}

			{#if metadata.contentEncoding}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						Content Encoding
					</dt>
					<dd class="font-mono text-sm text-surface-200">{metadata.contentEncoding}</dd>
				</div>
			{/if}

			{#if metadata.cacheControl}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						Cache Control
					</dt>
					<dd class="font-mono text-sm text-surface-200">{metadata.cacheControl}</dd>
				</div>
			{/if}

			{#if metadata.contentDisposition}
				<div class="py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						Content Disposition
					</dt>
					<dd class="mt-1 font-mono text-sm break-all text-surface-200">
						{metadata.contentDisposition}
					</dd>
				</div>
			{/if}

			{#if metadata.contentLanguage}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						Content Language
					</dt>
					<dd class="text-sm text-surface-200">{metadata.contentLanguage}</dd>
				</div>
			{/if}

			{#if metadata.expires}
				<div class="flex items-baseline justify-between gap-4 py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Expires</dt>
					<dd class="text-sm text-surface-200">{metadata.expires}</dd>
				</div>
			{/if}

			<div class="py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">ETag</dt>
				<dd class="mt-1 font-mono text-sm break-all text-surface-200">{metadata.etag}</dd>
			</div>

			<div class="flex items-baseline justify-between gap-4 py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Last Modified</dt>
				<dd class="text-sm text-surface-200">{formatDate(metadata.lastModified)}</dd>
			</div>

			{#if checksumRows.length > 0}
				<div class="py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Checksums</dt>
					<dd class="mt-1.5 space-y-1">
						{#each checksumRows as row (row.label)}
							<div class="flex items-baseline justify-between gap-4 text-xs">
								<span class="text-surface-400">{row.label}</span>
								<span class="font-mono break-all text-surface-200">{row.value}</span>
							</div>
						{/each}
					</dd>
				</div>
			{/if}

			{#if userMetaRows.length > 0}
				<div class="py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">
						User Metadata
					</dt>
					<dd class="mt-1.5 space-y-1">
						{#each userMetaRows as [key, value] (key)}
							<div class="flex items-baseline justify-between gap-4 text-xs">
								<span class="font-mono text-surface-400">{key}</span>
								<span class="break-all text-surface-200">{value}</span>
							</div>
						{/each}
					</dd>
				</div>
			{/if}

			{#if versions.length > 1 || (versions.length === 1 && versions[0].versionId !== 'null')}
				<div class="py-2.5">
					<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Versions</dt>
					<dd class="mt-1.5 space-y-1">
						{#each versions as ver (ver.versionId)}
							<div class="flex items-baseline justify-between gap-3 text-xs">
								<span class="truncate font-mono text-surface-200">{ver.versionId}</span>
								<span class="shrink-0 text-surface-400">
									{ver.isDeleteMarker ? 'Delete marker' : formatBytes(ver.size ?? 0)}
									{#if ver.isLatest}
										<span class="ml-1.5 text-accent-400">Latest</span>
									{/if}
								</span>
							</div>
						{/each}
					</dd>
				</div>
			{/if}

			<div class="py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Tags</dt>
				<dd class="mt-1.5 space-y-2">
					{#if tags.length > 0}
						<div class="space-y-1">
							{#each tags as tag (tag.key)}
								<div class="flex items-center justify-between gap-3 text-xs">
									<div class="min-w-0 truncate">
										<span class="font-mono text-surface-200">{tag.key}</span>
										<span class="ml-2 text-surface-400">{tag.value}</span>
									</div>
									<button
										type="button"
										disabled={savingTags}
										onclick={() => removeTag(tag.key)}
										class="text-danger-400 hover:text-danger-300 disabled:opacity-50"
									>
										Remove
									</button>
								</div>
							{/each}
						</div>
					{/if}
					<div class="flex items-center gap-2">
						<input
							type="text"
							bind:value={newTagKey}
							placeholder="Key"
							class="min-w-0 flex-1 rounded-md border border-surface-700 bg-surface-950 px-2.5 py-1 text-xs text-surface-100"
						/>
						<input
							type="text"
							bind:value={newTagValue}
							placeholder="Value"
							class="min-w-0 flex-1 rounded-md border border-surface-700 bg-surface-950 px-2.5 py-1 text-xs text-surface-100"
						/>
						<button
							type="button"
							disabled={savingTags}
							onclick={addTag}
							class="rounded-md bg-surface-800 px-2.5 py-1 text-xs font-medium text-surface-200 hover:bg-surface-700 disabled:opacity-50"
						>
							Add
						</button>
					</div>
				</dd>
			</div>
		</dl>

		<div class="mt-4 flex justify-end gap-3 border-t border-surface-800/60 pt-4">
			<button
				type="button"
				onclick={onclose}
				class="rounded-lg px-4 py-2 text-sm font-medium text-surface-400 transition-colors hover:bg-surface-800 hover:text-surface-200"
			>
				Close
			</button>
			<button
				type="button"
				onclick={onshare}
				class="rounded-lg bg-accent-500/15 px-4 py-2 text-sm font-medium text-accent-400 transition-colors hover:bg-accent-500/25"
			>
				Share
			</button>
		</div>
	{/if}
</Modal>
