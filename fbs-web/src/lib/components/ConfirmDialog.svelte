<script lang="ts">
	import { modalDialog } from '$lib/utils/focus-trap';

	interface Props {
		open: boolean;
		title: string;
		description?: string;
		confirmLabel?: string;
		destructive?: boolean;
		error?: string | null;
		loading?: boolean;
		onconfirm: () => void;
		oncancel: () => void;
	}

	const {
		open,
		title,
		description,
		confirmLabel = 'Confirm',
		destructive = false,
		error = null,
		loading = false,
		onconfirm,
		oncancel
	}: Props = $props();

	const titleId = $props.id();
</script>

{#if open}
	<dialog
		use:modalDialog={{ onclose: oncancel, dismissible: !loading }}
		tabindex="-1"
		aria-labelledby={titleId}
		class="m-auto max-h-[calc(100dvh-3rem)] w-[calc(100%-2rem)] max-w-md overflow-hidden rounded-xl border border-surface-700 bg-surface-900 p-0 text-surface-100 shadow-2xl shadow-black/40 outline-none backdrop:bg-black/60 backdrop:backdrop-blur-sm"
	>
		<div class="max-h-[calc(100dvh-3rem)] overflow-y-auto p-6">
			<h2 id={titleId} class="text-base font-semibold text-surface-100">
				{title}
			</h2>
			{#if description}
				<p class="mt-2 text-sm text-surface-400">{description}</p>
			{/if}

			{#if error}
				<p
					class="mt-4 rounded-lg border border-danger-500/20 bg-danger-500/5 px-3 py-2 text-xs text-danger-400"
				>
					{error}
				</p>
			{/if}

			<div class="mt-6 flex items-center justify-end gap-3">
				<button
					type="button"
					onclick={oncancel}
					disabled={loading}
					class="rounded-lg px-4 py-2 text-sm font-medium text-surface-400 transition-colors hover:bg-surface-800 hover:text-surface-200 disabled:opacity-50"
				>
					Cancel
				</button>
				<button
					type="button"
					onclick={onconfirm}
					disabled={loading}
					class="rounded-lg px-4 py-2 text-sm font-medium transition-colors disabled:opacity-50
						{destructive
						? 'bg-danger-500/15 text-danger-400 hover:bg-danger-500/25'
						: 'bg-accent-500/15 text-accent-400 hover:bg-accent-500/25'}"
				>
					{#if loading}
						Deleting...
					{:else}
						{confirmLabel}
					{/if}
				</button>
			</div>
		</div>
	</dialog>
{/if}
