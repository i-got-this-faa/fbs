<script lang="ts">
	import FileTypeIcon from '$lib/components/FileTypeIcon.svelte';
	import EmptyState from '$lib/components/EmptyState.svelte';
	import LoadingSpinner from '$lib/components/LoadingSpinner.svelte';
	import { getConnectionContext } from '$lib/stores/connection.svelte';
	import { getObjectsContext } from '$lib/stores/objects.svelte';
	import type { StorageObject } from '$lib/types/api';
	import { contentTypeIconName, formatBytes, keyBasename, timeAgo } from '$lib/utils/format';
	import {
		ChevronRightIcon,
		CopyIcon,
		DownloadIcon,
		LinkIcon,
		FolderIcon,
		SearchIcon
	} from 'lucide-svelte';
	import { untrack } from 'svelte';
	import {
		Table,
		TableHeader,
		TableBody,
		TableRow,
		TableHead,
		TableCell
	} from '$lib/components/table';

	interface Props {
		bucketName: string;
		refreshKey?: number;
		onopenmetadata: (object: StorageObject) => void;
		oncopyobject: (object: StorageObject) => void;
		onshare: (object: StorageObject) => void;
	}

	const { bucketName, refreshKey = 0, onopenmetadata, oncopyobject, onshare }: Props = $props();

	const objects = getObjectsContext();
	const connection = getConnectionContext();
	let searchQuery = $state('');
	let downloading = $state<string | null>(null);

	async function downloadFromDrive(object: StorageObject) {
		const client = connection.client;
		if (!client || downloading) return;
		const downloadTab = window.open('about:blank', '_blank');
		if (!downloadTab) {
			objects.error = 'Allow pop-ups to open the Google Drive download in a separate tab.';
			return;
		}
		downloadTab.opener = null;
		downloading = object.key;
		objects.error = null;
		try {
			const url = await client.getDriveDownloadUrl(object.bucketName, object.key);
			if (bucketName === object.bucketName && connection.client === client) {
				downloadTab.location.replace(url);
			} else {
				downloadTab.close();
			}
		} catch (err) {
			downloadTab.close();
			if (bucketName === object.bucketName && connection.client === client) {
				objects.error =
					err instanceof Error ? err.message : 'Failed to start Google Drive download';
			}
		} finally {
			downloading = null;
		}
	}

	function getFolderDisplayName(folderPrefix: string, parentPrefix: string): string {
		return folderPrefix.slice(parentPrefix.length).replace(/\/$/, '');
	}

	const filteredFolders = $derived(
		objects.commonPrefixes.filter((folder) => {
			const name = getFolderDisplayName(folder, objects.currentPrefix);
			return !searchQuery || name.toLowerCase().includes(searchQuery.toLowerCase());
		})
	);

	const filteredObjects = $derived(
		objects.items.filter((obj) => {
			const name = obj.key.split('/').pop() ?? obj.key;
			return !searchQuery || name.toLowerCase().includes(searchQuery.toLowerCase());
		})
	);

	const filteredObjectKeys = $derived(filteredObjects.map((obj) => obj.key));
	const allFilteredSelected = $derived(objects.areAllSelected(filteredObjectKeys));
	const hasFilteredItems = $derived(filteredFolders.length > 0 || filteredObjects.length > 0);
	/** Full spinner only on initial empty load; keep table during same-folder refresh */
	const showFullSpinner = $derived(objects.isLoading && !objects.isLoadingMore && objects.isEmpty);

	let lastBucket = $state('');

	// Clear local filter when navigating folders or switching buckets
	$effect(() => {
		void bucketName;
		void objects.currentPrefix;
		searchQuery = '';
	});

	$effect(() => {
		const bucket = bucketName;
		if (!bucket) return;
		untrack(() => {
			if (bucket !== lastBucket) {
				lastBucket = bucket;
				void objects.load(bucket, '');
			}
		});
	});

	$effect(() => {
		const key = refreshKey;
		if (key === 0 || !bucketName) return;
		untrack(() => {
			void objects.load(bucketName, objects.currentPrefix || '');
		});
	});

	function handleToggleAll() {
		if (filteredObjectKeys.length === 0) return;
		if (allFilteredSelected) {
			objects.deselectKeys(filteredObjectKeys);
		} else {
			// Preserve selections outside the filter; add filtered keys
			const existing = objects.selectedKeys;
			const toAdd = filteredObjectKeys.filter((key) => !existing.includes(key));
			objects.selectKeys([...existing, ...toAdd]);
		}
	}

	function handleLoadMore() {
		objects.loadMore();
	}
</script>

<div
	class="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-surface-800 bg-surface-900"
>
	<!-- Local breadcrumbs and Search -->
	<div class="flex h-12 shrink-0 items-center justify-between border-b border-surface-800 px-4">
		<!-- Breadcrumbs -->
		<nav
			class="flex flex-wrap items-center gap-1.5 text-base font-semibold"
			aria-label="Bucket navigation"
		>
			{#each objects.breadcrumbs as crumb, i (crumb.prefix)}
				{#if i > 0}
					<span class="font-normal text-surface-600">/</span>
				{/if}
				{#if i === objects.breadcrumbs.length - 1}
					<span class="text-surface-200">{crumb.label}</span>
				{:else}
					<button
						onclick={() => objects.navigateToPrefix(crumb.prefix)}
						class="font-semibold text-surface-400 transition-colors hover:text-accent-400"
					>
						{crumb.label}
					</button>
				{/if}
			{/each}
		</nav>

		<!-- Search Input -->
		<div class="relative w-full sm:w-64">
			<SearchIcon size={14} class="absolute top-1/2 left-3 -translate-y-1/2 text-surface-500" />
			<input
				type="text"
				bind:value={searchQuery}
				placeholder="Filter loaded items…"
				class="w-full rounded-lg border border-surface-800 bg-surface-950 py-1.5 pr-3 pl-9 text-sm text-surface-200 placeholder-surface-500 transition-colors outline-none focus:border-accent-500/50 focus:ring-1 focus:ring-accent-500/30"
			/>
		</div>
	</div>

	<!-- Files List Table -->
	<div class="min-h-0 flex-1 overflow-x-auto overflow-y-auto">
		{#if showFullSpinner}
			<LoadingSpinner label="Loading objects..." minHeight="14rem" />
		{:else if !hasFilteredItems}
			<div class="p-6">
				<EmptyState
					icon={FolderIcon}
					title="No items found"
					description={searchQuery
						? objects.isTruncated
							? 'No matches in loaded items. Load more to search further, or clear the filter.'
							: 'Try refining your filter.'
						: 'Upload files or drag them here.'}
				/>
			</div>
			{#if objects.isTruncated}
				<div class="flex justify-center border-t border-surface-800 p-4">
					<button
						onclick={handleLoadMore}
						disabled={objects.isLoadingMore}
						class="flex items-center gap-2 rounded-lg bg-surface-800 px-4 py-2 text-sm font-medium text-surface-300 transition-colors hover:bg-surface-700 hover:text-surface-100 disabled:opacity-50"
					>
						{#if objects.isLoadingMore}
							<div
								class="h-4 w-4 animate-spin rounded-full border-2 border-surface-500 border-t-surface-300"
							></div>
							Loading...
						{:else}
							Load More
						{/if}
					</button>
				</div>
			{/if}
		{:else}
			<div class="min-w-[760px]">
				<Table class="table-fixed">
					<TableHeader>
						<TableRow>
							<TableHead class="w-[40px]">
								<button
									onclick={handleToggleAll}
									aria-label="Select all visible objects"
									disabled={filteredObjectKeys.length === 0}
									class="flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors disabled:opacity-40 {allFilteredSelected
										? 'border-accent-500 bg-accent-500 text-white'
										: 'border-surface-600 bg-surface-800 hover:border-surface-500'}"
								>
									{#if allFilteredSelected}
										<svg
											width="10"
											height="10"
											viewBox="0 0 24 24"
											fill="none"
											stroke="currentColor"
											stroke-width="3"
											stroke-linecap="round"
											stroke-linejoin="round"><polyline points="20 6 9 17 4 12" /></svg
										>
									{/if}
								</button>
							</TableHead>
							<TableHead class="w-auto">Name</TableHead>
							<TableHead class="w-[120px] text-right">Size</TableHead>
							<TableHead class="w-[140px] text-right">Modified</TableHead>
							<TableHead class="w-[100px] text-right">Actions</TableHead>
						</TableRow>
					</TableHeader>
					<TableBody class={objects.isLoading && !objects.isLoadingMore ? 'opacity-70' : ''}>
						<!-- Folders -->
						{#each filteredFolders as folderPrefix (folderPrefix)}
							{@const name = getFolderDisplayName(folderPrefix, objects.currentPrefix)}
							{@const stats = objects.folderStats[folderPrefix]}
							<TableRow
								onclick={() => objects.navigateToPrefix(folderPrefix)}
								class="cursor-pointer"
							>
								<TableCell></TableCell>
								<TableCell>
									<div class="flex min-w-0 items-center gap-3">
										<div
											class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-accent-500/10 text-accent-400"
										>
											<FolderIcon size={15} />
										</div>
										<div class="min-w-0">
											<p class="truncate text-sm font-medium text-surface-200">{name}</p>
											<p class="truncate text-xs text-surface-500">
												{#if stats?.isLoading}
													Counting…
												{:else if stats?.error}
													Unavailable
												{:else if stats}
													{stats.objectCount.toLocaleString()}{stats.isPartial ? '+' : ''} objects
												{:else}
													Folder
												{/if}
											</p>
										</div>
									</div>
								</TableCell>
								<TableCell class="text-right text-sm text-surface-400 tabular-nums">
									{#if stats && !stats.isLoading && !stats.error && stats.objectCount > 0}
										{formatBytes(stats.size)}{stats.isPartial ? '+' : ''}
									{:else}
										—
									{/if}
								</TableCell>
								<TableCell class="text-right text-xs text-surface-500">
									{#if stats?.updatedAt && !stats.isLoading && !stats.error}
										{timeAgo(stats.updatedAt)}
									{:else}
										—
									{/if}
								</TableCell>
								<TableCell class="text-right text-surface-600">
									<div class="flex justify-end pr-2">
										<ChevronRightIcon size={14} />
									</div>
								</TableCell>
							</TableRow>
						{/each}

						<!-- Files (Objects) -->
						{#each filteredObjects as obj (obj.id)}
							{@const checked = objects.selectedKeys.includes(obj.key)}
							<TableRow>
								<TableCell>
									<div class="flex items-center">
										<button
											onclick={() => objects.toggleSelected(obj.key)}
											aria-label="Select {obj.key}"
											class="flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors {checked
												? 'border-accent-500 bg-accent-500 text-white'
												: 'border-surface-600 bg-surface-800 hover:border-surface-500'}"
										>
											{#if checked}
												<svg
													width="10"
													height="10"
													viewBox="0 0 24 24"
													fill="none"
													stroke="currentColor"
													stroke-width="3"
													stroke-linecap="round"
													stroke-linejoin="round"><polyline points="20 6 9 17 4 12" /></svg
												>
											{/if}
										</button>
									</div>
								</TableCell>

								<TableCell>
									<!-- Click name to open details modal -->
									<button
										type="button"
										onclick={() => onopenmetadata(obj)}
										class="group flex min-w-0 items-center gap-3 text-left outline-none"
									>
										<div
											class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-surface-800 text-surface-400 transition-colors group-hover:bg-surface-700 group-hover:text-surface-200"
										>
											<FileTypeIcon type={contentTypeIconName(obj.contentType)} size={14} />
										</div>
										<div class="min-w-0">
											<p
												class="truncate text-sm font-medium text-surface-200 transition-colors group-hover:text-accent-400"
											>
												{keyBasename(obj.key)}
											</p>
											<p class="truncate text-xs text-surface-500">{obj.contentType}</p>
										</div>
									</button>
								</TableCell>

								<TableCell class="text-right text-sm text-surface-400 tabular-nums">
									{formatBytes(obj.size)}
								</TableCell>
								<TableCell class="text-right text-xs text-surface-500">
									{timeAgo(obj.updatedAt)}
								</TableCell>
								<TableCell class="text-right">
									<div class="flex items-center justify-end gap-1">
										{#if obj.storageProvider === 'google_drive'}
											<button
												type="button"
												onclick={() => downloadFromDrive(obj)}
												disabled={downloading !== null}
												class="rounded-md p-1.5 text-surface-500 transition-colors hover:bg-surface-800 hover:text-surface-200 disabled:opacity-50"
												aria-label={`Download ${obj.key} from Google Drive`}
												title="Download from Google Drive"
											>
												<DownloadIcon size={14} />
											</button>
										{/if}
										<button
											onclick={() => onshare(obj)}
											class="rounded-md p-1.5 text-surface-500 transition-colors hover:bg-surface-800 hover:text-surface-200"
											aria-label={`Share ${obj.key}`}
										>
											<LinkIcon size={14} />
										</button>
										<button
											onclick={() => oncopyobject(obj)}
											class="rounded-md p-1.5 text-surface-500 transition-colors hover:bg-surface-800 hover:text-surface-200"
											aria-label="Copy"
										>
											<CopyIcon size={14} />
										</button>
									</div>
								</TableCell>
							</TableRow>
						{/each}
					</TableBody>
				</Table>

				<!-- Load More for Truncated Listings -->
				{#if objects.isTruncated}
					<div class="flex justify-center border-t border-surface-800 p-4">
						<button
							onclick={handleLoadMore}
							disabled={objects.isLoadingMore}
							class="flex items-center gap-2 rounded-lg bg-surface-800 px-4 py-2 text-sm font-medium text-surface-300 transition-colors hover:bg-surface-700 hover:text-surface-100 disabled:opacity-50"
						>
							{#if objects.isLoadingMore}
								<div
									class="h-4 w-4 animate-spin rounded-full border-2 border-surface-500 border-t-surface-300"
								></div>
								Loading...
							{:else}
								Load More
							{/if}
						</button>
					</div>
				{/if}
			</div>
		{/if}
	</div>
</div>
