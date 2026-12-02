<script lang="ts">
	import { isHttpError } from '@sveltejs/kit';
	import { TriangleAlertIcon } from 'lucide-svelte';

	const { error }: { error: unknown } = $props();

	type ErrorDetails = Pick<App.Error, 'message' | 'kind' | 'timestamp'>;

	function parseAppError(value: unknown): ErrorDetails {
		if (isHttpError(value)) {
			return parseAppError(value.body);
		}

		if (value && typeof value === 'object' && 'message' in value) {
			const record = value as Partial<ErrorDetails>;
			if (typeof record.message === 'string' && record.message.trim().length > 0) {
				return {
					message: record.message,
					kind: typeof record.kind === 'string' && record.kind ? record.kind : 'Error',
					timestamp: typeof record.timestamp === 'number' ? record.timestamp : Date.now()
				};
			}
		}

		if (value instanceof Error && value.message) {
			return {
				message: value.message,
				kind: value.name || 'Error',
				timestamp: Date.now()
			};
		}

		return {
			message: 'Unknown error',
			kind: 'UnknownError',
			timestamp: Date.now()
		};
	}

	const parsedError = $derived(parseAppError(error));
</script>

<div class="flex min-h-[60vh] items-center justify-center">
	<div class="max-w-md text-center">
		<div class="mb-4 flex justify-center text-surface-500 opacity-40">
			<TriangleAlertIcon size={48} />
		</div>
		<h2 class="mb-2 text-lg font-semibold text-surface-200">{parsedError.message}</h2>
		<p class="mb-1 text-sm text-surface-500">{parsedError.kind}</p>
		<p class="text-xs text-surface-600">
			{new Date(parsedError.timestamp).toLocaleString()}
		</p>
	</div>
</div>
