<script lang="ts">
	import Modal from '$lib/components/Modal.svelte';
	import LoadingSpinner from '$lib/components/LoadingSpinner.svelte';
	import FileTypeIcon from '$lib/components/FileTypeIcon.svelte';
	import type { ObjectMetadata } from '$lib/types/api';
	import { formatBytes, formatDate, contentTypeIconName } from '$lib/utils/format';

	interface Props {
		open: boolean;
		metadata: ObjectMetadata | null;
		isLoading: boolean;
		onclose: () => void;
		onshare: () => void;
	}

	const { open, metadata, isLoading, onclose, onshare }: Props = $props();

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
		<dl class="divide-y divide-surface-800/50">
			<div class="py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Key</dt>
				<dd class="mt-1 text-sm break-all text-surface-200">{metadata.key}</dd>
			</div>

			<div class="flex items-baseline justify-between gap-4 py-2.5">
				<dt class="text-xs font-medium tracking-wider text-surface-500 uppercase">Bucket</dt>
				<dd class="text-sm text-surface-200">{metadata.bucketName}</dd>
			</div>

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
