<script lang="ts">
	import type { Snippet } from 'svelte';
	import { modalDialog } from '$lib/utils/focus-trap';

	interface Props {
		open: boolean;
		title: string;
		description?: string;
		children: Snippet;
		onclose: () => void;
	}

	const { open, title, description, children, onclose }: Props = $props();
	const titleId = $props.id();
</script>

{#if open}
	<dialog
		use:modalDialog={{ onclose }}
		tabindex="-1"
		aria-labelledby={titleId}
		class="m-auto max-h-[calc(100dvh-3rem)] w-[calc(100%-2rem)] max-w-lg overflow-hidden rounded-xl border border-surface-700 bg-surface-900 p-0 text-surface-100 shadow-2xl shadow-black/40 outline-none backdrop:bg-black/60 backdrop:backdrop-blur-sm"
	>
		<div class="max-h-[calc(100dvh-3rem)] overflow-y-auto p-6">
			<div class="mb-5">
				<h2 id={titleId} class="text-base font-semibold text-surface-100">{title}</h2>
				{#if description}
					<p class="mt-1 text-sm text-surface-500">{description}</p>
				{/if}
			</div>

			{@render children()}
		</div>
	</dialog>
{/if}
