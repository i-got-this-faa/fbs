import { describe, expect, test } from 'bun:test';
import { safeRandomId, sha256Hex, sha256HexPure } from '../src/lib/utils/crypto';
import { MockFbsClient } from '../src/lib/services/mock-client';

describe('HTTP-safe crypto utilities', () => {
	test('sha256HexPure matches published FIPS 180-4 test vectors', async () => {
		const enc = new TextEncoder();
		expect(sha256HexPure(enc.encode(''))).toBe(
			'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'
		);
		expect(sha256HexPure(enc.encode('abc'))).toBe(
			'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'
		);
		expect(await sha256Hex('abc')).toBe(
			'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'
		);
	});

	test('safeRandomId generates unique non-empty IDs', () => {
		const a = safeRandomId();
		const b = safeRandomId();
		expect(a.length).toBeGreaterThan(8);
		expect(a).not.toBe(b);
	});
});

describe('MockFbsClient state isolation', () => {
	test('mutating keys and buckets in one mock client does not leak to a fresh client', async () => {
		const clientA = new MockFbsClient();
		const keysA = await clientA.listKeys();
		const target = keysA[0];
		expect(target.isActive).toBe(true);

		await clientA.updateKey(target.id, { isActive: false });
		await clientA.transferBucketOwnership('media-assets', 'usr_999');

		const clientB = new MockFbsClient();
		const keysB = await clientB.listKeys();
		const freshKey = keysB.find((k) => k.id === target.id);
		expect(freshKey?.isActive).toBe(true);

		const bucketsB = await clientB.listBuckets();
		const freshBucket = bucketsB.find((b) => b.name === 'media-assets');
		expect(freshBucket?.ownerId).toBe('usr_001');
	});
});
