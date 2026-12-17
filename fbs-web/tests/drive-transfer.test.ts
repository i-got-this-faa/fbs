import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test';
import { FbsApiClient } from '../src/lib/services/api-client';
import {
	readDriveDownload,
	readDriveUpload,
	startDriveUpload
} from '../src/lib/services/drive-transfer';

const fbs = 'https://fbs.test';
const drive = 'https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable&upload_id=id';
const session = { upload_id: 'reserved-id', upload_url: drive };
let fetchSpy: ReturnType<typeof spyOn<typeof globalThis, 'fetch'>>;

beforeEach(() => {
	fetchSpy = spyOn(globalThis, 'fetch');
});
afterEach(() => {
	fetchSpy.mockRestore();
});

function mockFetch(implementation: (...args: Parameters<typeof fetch>) => Promise<Response>) {
	fetchSpy.mockImplementation(Object.assign(implementation, { preconnect: Bun.fetch.preconnect }));
}

test('resumes at the acknowledged offset and retries completion without uploading bytes to FBS', async () => {
	const size = 8 * 1024 * 1024 + 2;
	const requests: Request[] = [];
	let finalizations = 0;
	mockFetch(async (input, init) => {
		const request = new Request(input, init);
		requests.push(request);
		switch (request.url) {
			case `${fbs}/api/management/drive/uploads`:
				expect(await request.clone().json()).toEqual({
					bucket: 'media',
					key: 'a/movie.mp4',
					size,
					content_type: 'video/mp4'
				});
				return Response.json(session);
			case drive:
				expect(init?.credentials).toBe('omit');
				expect(request.headers.has('Authorization')).toBe(false);
				switch (request.headers.get('Content-Range')) {
					case `bytes 0-${size - 3}/${size}`:
						throw new TypeError('Response lost');
					case `bytes */${size}`:
						return new Response(null, { status: 308, headers: { Range: `bytes=0-${size - 4}` } });
					case `bytes ${size - 3}-${size - 1}/${size}`:
						expect((await request.clone().arrayBuffer()).byteLength).toBe(3);
						return Response.json({}, { status: 201 });
				}
				break;
			case `${fbs}/api/management/drive/uploads/${session.upload_id}/complete`:
				expect(await request.clone().json()).toEqual({});
				return new Response(null, { status: ++finalizations === 1 ? 502 : 204 });
		}
		throw new Error(`Unexpected request: ${request.url}`);
	});
	const client = new FbsApiClient(fbs, 'fbs-token');
	await client.uploadObject(
		{
			bucket: 'media',
			key: 'a/movie.mp4',
			contentType: 'video/mp4',
			body: new Blob([new Uint8Array(size)])
		},
		{ onCompletionError: async () => 'retry' }
	);
	expect(finalizations).toBe(2);
	expect(
		requests
			.filter((request) => new URL(request.url).origin === fbs)
			.map((request) => request.method)
	).toEqual(['POST', 'POST', 'POST']);
	expect(requests.filter((request) => request.url === drive)).toHaveLength(3);
});

test('recovers lost final responses without starting a second Drive session', async () => {
	const complete = `${fbs}/api/management/drive/uploads/${session.upload_id}/complete`;
	const requests: string[] = [];
	let completions = 0;
	let uploadedBody: string | undefined;
	mockFetch(async (input, init) => {
		const request = new Request(input, init);
		requests.push(request.url);
		if (request.url === `${fbs}/api/management/drive/uploads`) {
			return Response.json(session);
		}
		if (request.url === drive) {
			const range = request.headers.get('Content-Range');
			if (range === 'bytes 0-4/5') {
				uploadedBody = await request.text();
				throw new TypeError('Drive committed the file but its final response was lost');
			}
			if (range === 'bytes */5') {
				expect(request.body).toBeNull();
				return Response.json({}, { status: 200 });
			}
		}
		if (request.url === complete) {
			if (++completions === 1) {
				throw new TypeError('FBS committed the object but its response was lost');
			}
			return new Response(null, { status: 204 });
		}
		throw new Error(`Unexpected request: ${request.method} ${request.url}`);
	});

	await new FbsApiClient(fbs, 'fbs-token').uploadObject(
		{ bucket: 'media', key: 'hello.txt', body: 'hello' },
		{ onCompletionError: async () => 'retry' }
	);
	expect(uploadedBody).toBe('hello');
	expect(requests).toEqual([
		`${fbs}/api/management/drive/uploads`,
		drive,
		drive,
		complete,
		complete
	]);
});

test('falls back to S3 only when Drive is disabled or the bucket uses local storage', async () => {
	const client = new FbsApiClient(fbs, 'fbs-token');
	const request = { bucket: 'media', key: 'a.txt', body: 'text' };
	for (const status of [404, 204, 409, 502]) {
		const storage: string[] = [];
		mockFetch(async (input, init) => {
			const request = new Request(input, init);
			if (request.method === 'POST') return new Response(null, { status });
			storage.push(await request.text());
			return new Response(null, { status: 200 });
		});
		if (status === 404 || status === 204) {
			await client.uploadObject(request);
			expect(storage).toEqual(['text']);
		} else {
			await expect(client.uploadObject(request)).rejects.toThrow(`HTTP ${status}`);
			expect(storage).toEqual([]);
		}
	}
});

test('accepts only HTTPS Drive links and keeps authorized downloads off FBS', async () => {
	for (const url of [
		'javascript:alert(1)',
		'https://www.googleapis.com.attacker.test/',
		'http://drive.google.com/uc'
	]) {
		expect(() => readDriveDownload({ download_url: url })).toThrow('Invalid');
	}
	expect(() =>
		readDriveUpload({
			...session,
			upload_url: drive.replace('www.googleapis.com', 'upload.invalid')
		})
	).toThrow('Invalid');
	const downloadURL = 'https://drive.usercontent.google.com/download?id=file-id';
	mockFetch(async (input, init) => {
		const request = new Request(input, init);
		expect(request.url).toBe(`${fbs}/api/management/drive/download?bucket=media&key=some%2Ffile`);
		expect(request.headers.get('Authorization')).toBe('Bearer fbs-token');
		return Response.json({ download_url: downloadURL });
	});
	const client = new FbsApiClient(fbs, 'fbs-token');
	expect(await client.getDriveDownloadUrl('media', 'some/file')).toBe(downloadURL);
});

test('honors retry-after when starting a Drive upload without falling back to S3', async () => {
	let starts = 0;
	const calls: string[] = [];
	mockFetch(async (input, init) => {
		const request = new Request(input, init);
		calls.push(request.url);
		if (request.url === `${fbs}/api/management/drive/uploads`) {
			return ++starts === 1
				? new Response(null, { status: 429, headers: { 'Retry-After': '0' } })
				: Response.json(session);
		}
		if (request.url === drive) return new Response(null, { status: 201 });
		if (request.url.endsWith('/complete')) return new Response(null, { status: 204 });
		throw new Error('Unexpected request');
	});
	await new FbsApiClient(fbs, 'fbs-token').uploadObject({
		bucket: 'media',
		key: 'small.txt',
		body: 'bytes'
	});
	const url = `${fbs}/api/management/drive/uploads`;
	expect(calls).toEqual([url, url, drive, `${url}/${session.upload_id}/complete`]);
});

test('can cancel while waiting for the Drive start window', async () => {
	const controller = new AbortController();
	let starts = 0;
	const pending = startDriveUpload(async () => {
		starts++;
		return new Response(null, { status: 429, headers: { 'Retry-After': '60' } });
	}, controller.signal);
	setTimeout(() => controller.abort(new Error('cancel test')), 0);
	await expect(pending).rejects.toThrow('cancel test');
	expect(starts).toBe(1);
});

test('stops retrying if Drive remains rate limited', async () => {
	let starts = 0;
	const result = await startDriveUpload(async () => {
		starts++;
		return new Response(null, { status: 429, headers: { 'Retry-After': '0' } });
	});
	expect(result.status).toBe(429);
	expect(starts).toBe(3);
});
