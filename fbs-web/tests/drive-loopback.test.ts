import { expect, test } from 'bun:test';
import { FbsApiClient } from '../src/lib/services/api-client';
test('large loopback Drive/FBS round trip', async () => {
	const payload = new Uint8Array(17 * 1024 * 1024 + 183);
	for (let i = 0; i < payload.length; i++) payload[i] = (i * 43 + (i >> 13)) % 253;
	const stored = new Uint8Array(payload.length);
	const hash = (bytes: Uint8Array) => new Bun.CryptoHasher('sha256').update(bytes).digest('hex');
	let bytes = 0,
		chunks = 0,
		controlBytes = 0,
		commits = 0,
		probes = 0;
	const upload = 'https://www.googleapis.com/upload/drive/v3/files?upload_id=ephemeral';
	const download = 'https://drive.google.com/uc?id=ephemeral';
	const drive = Bun.serve({
		hostname: '127.0.0.1',
		port: 0,
		async fetch(r) {
			expect(r.headers.has('authorization')).toBe(false);
			if (r.method === 'GET') return new Response(stored);
			const range = r.headers.get('content-range');
			if (range === 'bytes */' + payload.length) {
				probes++;
				return new Response(null, { status: 308, headers: { Range: 'bytes=0-' + (bytes - 1) } });
			}
			const data = new Uint8Array(await r.arrayBuffer());
			expect(range).toBe('bytes ' + bytes + '-' + (bytes + data.length - 1) + '/' + payload.length);
			stored.set(data, bytes);
			bytes += data.length;
			chunks++;
			if (chunks === 1) return new Response(null, { status: 503 });
			return bytes === payload.length
				? new Response(null, { status: 201 })
				: new Response(null, { status: 308, headers: { Range: 'bytes=0-' + (bytes - 1) } });
		}
	});
	const control = Bun.serve({
		hostname: '127.0.0.1',
		port: 0,
		async fetch(r) {
			const body = await r.text();
			controlBytes += body.length;
			expect(r.headers.get('authorization')).toBe('Bearer dummy');
			if (r.url.includes('/download?')) return Response.json({ download_url: download });
			if (r.url.endsWith('/complete')) {
				expect(body).toBe('{}');
				expect(bytes).toBe(payload.length);
				commits++;
				return new Response(null, { status: 204 });
			}
			expect(JSON.parse(body)).toEqual({
				bucket: 'media',
				key: 'large.bin',
				size: payload.length,
				content_type: 'application/octet-stream'
			});
			return Response.json({ upload_id: 'ephemeral', upload_url: upload });
		}
	});
	// Route validated Google URLs to the loopback emulator; no Google requests leave the host.
	const native = globalThis.fetch;
	globalThis.fetch = Object.assign(
		(input: Parameters<typeof fetch>[0], init?: Parameters<typeof fetch>[1]) => {
			const url = String(input);
			if (url === upload || url === download) return native(drive.url, init);
			if (url.startsWith(control.url.origin + '/')) return native(input, init);
			throw Error('Unexpected destination');
		},
		{ preconnect: native.preconnect }
	) as typeof fetch;
	try {
		const client = new FbsApiClient(control.url.origin, 'dummy');
		await client.uploadObject({ bucket: 'media', key: 'large.bin', body: new Blob([payload]) });
		const link = await client.getDriveDownloadUrl('media', 'large.bin');
		expect(link).toBe(download);
		const returned = new Uint8Array(await (await fetch(link)).arrayBuffer());
		expect(hash(returned)).toBe(hash(payload));
		expect(chunks).toBe(3);
		expect(probes).toBe(1);
		expect(commits).toBe(1);
		expect(controlBytes).toBe(96);
	} finally {
		globalThis.fetch = native;
		control.stop(true);
		drive.stop(true);
	}
});
