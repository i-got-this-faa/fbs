const chunkSize = 8 * 1024 * 1024;
const maxRetries = 4;
const maxStartRetries = 2;
const maxStartWaitSeconds = 60;

/** Retry only rejected upload starts; an accepted request may already own a session. */
export async function startDriveUpload(
	start: () => Promise<Response>,
	signal?: AbortSignal
): Promise<Response> {
	for (let retries = 0; ; retries++) {
		signal?.throwIfAborted();
		const response = await start();
		if (response.status !== 429 || retries === maxStartRetries) return response;
		const header = response.headers.get('Retry-After');
		const seconds = header !== null && /^\d+$/.test(header) ? Number(header) : NaN;
		if (!Number.isSafeInteger(seconds) || seconds > maxStartWaitSeconds) return response;
		await response.body?.cancel().catch(() => undefined);
		await retryDelay(seconds * 1000, signal);
	}
}

export function readDriveUpload(value: unknown): { id: string; url: string } {
	if (
		!value ||
		typeof value !== 'object' ||
		!('upload_id' in value) ||
		typeof value.upload_id !== 'string' ||
		!value.upload_id ||
		!('upload_url' in value) ||
		typeof value.upload_url !== 'string'
	) {
		throw new Error('Invalid Google Drive upload session');
	}
	return { id: value.upload_id, url: driveURL(value.upload_url, 'upload') };
}

export function readDriveDownload(value: unknown): string {
	if (
		!value ||
		typeof value !== 'object' ||
		!('download_url' in value) ||
		typeof value.download_url !== 'string'
	) {
		throw new Error('Invalid Google Drive download link');
	}
	return driveURL(value.download_url, 'download');
}

function driveURL(raw: string, action: 'upload' | 'download'): string {
	const url = URL.parse(raw);
	const hosts =
		action === 'upload'
			? ['www.googleapis.com', 'upload.googleapis.com']
			: ['drive.google.com', 'drive.usercontent.google.com'];
	if (
		!url ||
		url.protocol !== 'https:' ||
		!hosts.includes(url.host) ||
		url.username ||
		url.password ||
		url.hash ||
		(action === 'upload' &&
			(url.pathname !== '/upload/drive/v3/files' || !url.searchParams.get('upload_id')))
	) {
		throw new Error(`Invalid Google Drive ${action} URL`);
	}
	return url.href;
}

/** Send each chunk to Drive and resume at Google's acknowledged offset after an interruption. */
export async function uploadToDrive(
	url: string,
	file: Blob,
	contentType: string,
	onProgress: (confirmedBytes: number) => void,
	signal?: AbortSignal
): Promise<void> {
	let offset = 0;
	let sentUntil = 0;
	let probing = false;
	let retries = 0;
	while (true) {
		signal?.throwIfAborted();
		const headers = new Headers({ 'Content-Type': contentType });
		let body: Blob | undefined;
		if (probing) {
			headers.set('Content-Range', `bytes */${file.size}`);
		} else {
			sentUntil = Math.min(offset + chunkSize, file.size);
			body = file.slice(offset, sentUntil);
			if (file.size > 0) {
				headers.set('Content-Range', `bytes ${offset}-${sentUntil - 1}/${file.size}`);
			}
		}
		// A resumable response uses HTTP 308 without Location. Fetch exposes it in follow mode.
		const response = await fetch(url, {
			method: 'PUT',
			body,
			headers,
			signal,
			credentials: 'omit'
		}).catch(() => null);
		signal?.throwIfAborted();
		if (response?.status === 200 || response?.status === 201) {
			await response.body?.cancel().catch(() => undefined);
			onProgress(file.size);
			return;
		}
		await response?.body?.cancel().catch(() => undefined);
		if (response?.status === 308) {
			const confirmed = confirmedOffset(response.headers.get('Range'));
			if (confirmed < offset || confirmed > sentUntil) {
				throw new Error('Google Drive returned an unexpected upload offset');
			}
			probing = file.size > 0 && confirmed === file.size;
			if (confirmed > offset) {
				offset = confirmed;
				retries = 0;
				onProgress(offset);
				continue;
			}
		} else if (!response || response.status === 429 || response.status >= 500) {
			probing = true;
		} else if (response.status === 404 || response.status === 410) {
			throw new Error('Google Drive upload session expired. Start the upload again.');
		} else {
			throw new Error(`Google Drive upload failed (HTTP ${response.status})`);
		}
		if (retries === maxRetries) {
			throw new Error('Google Drive upload stalled. Start the upload again.');
		}
		await retryDelay(250 * 2 ** retries, signal);
		retries += 1;
	}
}

function confirmedOffset(range: string | null): number {
	if (!range) return 0;
	const end = /^bytes=0-(\d+)$/i.exec(range)?.[1];
	const next = Number(end) + 1;
	if (!Number.isSafeInteger(next)) {
		throw new Error('Google Drive returned an invalid byte range');
	}
	return next;
}

function retryDelay(milliseconds: number, signal?: AbortSignal): Promise<void> {
	return new Promise((resolve, reject) => {
		signal?.throwIfAborted();
		const timeout = setTimeout(() => {
			signal?.removeEventListener('abort', abort);
			resolve();
		}, milliseconds);
		function abort() {
			clearTimeout(timeout);
			reject(signal?.reason);
		}
		signal?.addEventListener('abort', abort, { once: true });
	});
}
