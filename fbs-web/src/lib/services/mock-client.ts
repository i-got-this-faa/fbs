import type {
	AccessKey,
	ActivityItem,
	Bucket,
	BucketLocation,
	BucketLoggingConfig,
	BucketObjectLockConfig,
	BucketObjectOwnership,
	BucketVersioningStatus,
	BucketWebsiteConfig,
	CopyObjectRequest,
	CopyObjectResult,
	CreateKeyRequest,
	CreateKeyResponse,
	DashboardMetrics,
	DeleteObjectsResult,
	FbsClient,
	HeadBucketResult,
	ListActivityOptions,
	ListObjectsOptions,
	ListObjectsV1Options,
	ObjectListing,
	ObjectListingV1,
	ObjectMetadata,
	ObjectVersionItem,
	PublicAccessBlockConfig,
	PublicObjectUrl,
	PublicObjectUrlOptions,
	S3BucketList,
	S3Tag,
	ServerConfig,
	StorageObject,
	UpdateKeyRequest,
	UploadObjectOptions,
	UploadObjectRequest,
	BucketGrant,
	CreateBucketGrantRequest,
	UpdateBucketGrantRequest
} from '$lib/types/api';
import type { CreateShareLinkRequest, ShareLink } from '$lib/types/api';
import { MockShareLinks } from './mock-share-links';
import { createMockGrantBatch } from './mock-grants';
import { mergeGrants } from '$lib/utils/grants';
import { safeRandomId } from '$lib/utils/crypto';

/** Simulates network delay */
const delay = (ms = 200) => new Promise((r) => setTimeout(r, ms + Math.random() * 100));

const randomId = () => safeRandomId();
const isoNow = () => new Date().toISOString();
const isoAgo = (days: number) => new Date(Date.now() - days * 86400000).toISOString();

// ── Seed Data ───────────────────────────────────────────────────────────────
const MOCK_BUCKETS: Bucket[] = [
	{ name: 'media-assets', ownerId: 'usr_001', createdAt: isoAgo(30) },
	{ name: 'backups', ownerId: 'usr_001', createdAt: isoAgo(25) },
	{ name: 'user-uploads', ownerId: 'usr_002', createdAt: isoAgo(14) },
	{ name: 'static-site', ownerId: 'usr_001', createdAt: isoAgo(7) },
	{ name: 'logs', ownerId: 'usr_001', createdAt: isoAgo(3) }
];

const MOCK_OBJECTS: StorageObject[] = [
	// media-assets
	{
		id: randomId(),
		bucketName: 'media-assets',
		key: 'images/hero-banner.jpg',
		size: 2_450_000,
		etag: '"a1b2c3d4e5f6"',
		contentType: 'image/jpeg',
		createdAt: isoAgo(10),
		updatedAt: isoAgo(10)
	},
	{
		id: randomId(),
		bucketName: 'media-assets',
		key: 'images/logo.png',
		size: 45_200,
		etag: '"b2c3d4e5f6a1"',
		contentType: 'image/png',
		createdAt: isoAgo(9),
		updatedAt: isoAgo(9)
	},
	{
		id: randomId(),
		bucketName: 'media-assets',
		key: 'images/photos/team-photo.jpg',
		size: 5_800_000,
		etag: '"c3d4e5f6a1b2"',
		contentType: 'image/jpeg',
		createdAt: isoAgo(5),
		updatedAt: isoAgo(5)
	},
	{
		id: randomId(),
		bucketName: 'media-assets',
		key: 'videos/intro.mp4',
		size: 84_500_000,
		etag: '"d4e5f6a1b2c3"',
		contentType: 'video/mp4',
		createdAt: isoAgo(8),
		updatedAt: isoAgo(8)
	},
	{
		id: randomId(),
		bucketName: 'media-assets',
		key: 'documents/readme.md',
		size: 3_200,
		etag: '"e5f6a1b2c3d4"',
		contentType: 'text/markdown',
		createdAt: isoAgo(3),
		updatedAt: isoAgo(1)
	},
	// backups
	{
		id: randomId(),
		bucketName: 'backups',
		key: 'db/2026-04-10.sql.gz',
		size: 156_000_000,
		etag: '"f6a1b2c3d4e5"',
		contentType: 'application/gzip',
		createdAt: isoAgo(8),
		updatedAt: isoAgo(8)
	},
	{
		id: randomId(),
		bucketName: 'backups',
		key: 'db/2026-04-15.sql.gz',
		size: 162_000_000,
		etag: '"a1b2c3d4e501"',
		contentType: 'application/gzip',
		createdAt: isoAgo(3),
		updatedAt: isoAgo(3)
	},
	{
		id: randomId(),
		bucketName: 'backups',
		key: 'config/server.toml',
		size: 1_850,
		etag: '"b2c3d4e5f601"',
		contentType: 'application/toml',
		createdAt: isoAgo(2),
		updatedAt: isoAgo(1)
	},
	// user-uploads
	{
		id: randomId(),
		bucketName: 'user-uploads',
		key: 'avatars/user-001.webp',
		size: 28_400,
		etag: '"c3d4e5f6a102"',
		contentType: 'image/webp',
		createdAt: isoAgo(6),
		updatedAt: isoAgo(6)
	},
	{
		id: randomId(),
		bucketName: 'user-uploads',
		key: 'avatars/user-002.webp',
		size: 31_200,
		etag: '"d4e5f6a1b203"',
		contentType: 'image/webp',
		createdAt: isoAgo(4),
		updatedAt: isoAgo(4)
	},
	{
		id: randomId(),
		bucketName: 'user-uploads',
		key: 'files/report-q1.pdf',
		size: 4_200_000,
		etag: '"e5f6a1b2c304"',
		contentType: 'application/pdf',
		createdAt: isoAgo(2),
		updatedAt: isoAgo(2)
	},
	// static-site
	{
		id: randomId(),
		bucketName: 'static-site',
		key: 'index.html',
		size: 12_400,
		etag: '"f6a1b2c3d405"',
		contentType: 'text/html',
		createdAt: isoAgo(1),
		updatedAt: isoAgo(1)
	},
	{
		id: randomId(),
		bucketName: 'static-site',
		key: 'assets/style.css',
		size: 8_900,
		etag: '"a1b2c3d4e506"',
		contentType: 'text/css',
		createdAt: isoAgo(1),
		updatedAt: isoAgo(1)
	},
	{
		id: randomId(),
		bucketName: 'static-site',
		key: 'assets/app.js',
		size: 45_600,
		etag: '"b2c3d4e5f607"',
		contentType: 'application/javascript',
		createdAt: isoAgo(1),
		updatedAt: isoAgo(1)
	},
	// logs
	{
		id: randomId(),
		bucketName: 'logs',
		key: 'access/2026-04-17.log',
		size: 890_000,
		etag: '"c3d4e5f6a108"',
		contentType: 'text/plain',
		createdAt: isoAgo(0),
		updatedAt: isoAgo(0)
	}
];

const MOCK_KEYS: AccessKey[] = [
	{
		id: 'usr_001',
		displayName: 'Admin User',
		accessKeyId: 'AKFBS0001ADMIN',
		sigV4AccessKeyId: 'FBSK0001ADMIN',
		role: 'admin',
		isActive: true,
		createdAt: isoAgo(30),
		updatedAt: isoAgo(5)
	},
	{
		id: 'usr_002',
		displayName: 'App Service',
		accessKeyId: 'AKFBS0002SVCAPP',
		sigV4AccessKeyId: 'FBSK0002SVCAPP',
		role: 'member',
		isActive: true,
		createdAt: isoAgo(14),
		updatedAt: isoAgo(14)
	},
	{
		id: 'usr_003',
		displayName: 'CI Pipeline',
		accessKeyId: 'AKFBS0003CIPIPE',
		sigV4AccessKeyId: 'FBSK0003CIPIPE',
		role: 'member',
		isActive: false,
		createdAt: isoAgo(20),
		updatedAt: isoAgo(2)
	}
];

/**
 * Mock implementation of FbsClient for development before F10 is ready.
 * Returns realistic fake data matching the SQLite schema.
 */
export class MockFbsClient implements FbsClient {
	private shareLinks = new MockShareLinks();

	async createShareLink(req: CreateShareLinkRequest): Promise<ShareLink> {
		await delay();
		if (
			!this.objects.some(
				(object) =>
					object.bucketName === req.bucket.trim() && object.key === req.key.replace(/^\//, '')
			)
		) {
			throw new Error('Object not found');
		}
		return this.shareLinks.create(req);
	}

	async listShareLinks(bucket?: string): Promise<ShareLink[]> {
		await delay();
		return this.shareLinks.list(bucket);
	}

	async deleteShareLink(code: string): Promise<void> {
		await delay();
		this.shareLinks.remove(code);
	}
	private buckets = structuredClone(MOCK_BUCKETS);
	private objects = structuredClone(MOCK_OBJECTS);
	private keys = structuredClone(MOCK_KEYS);
	private bucketVersioning = new Map<string, BucketVersioningStatus>();
	private bucketTags = new Map<string, S3Tag[]>();
	private bucketObjectLock = new Map<string, BucketObjectLockConfig>();
	private bucketLifecycle = new Map<string, string>();
	private objectTags = new Map<string, S3Tag[]>();
	private objectLegalHold = new Map<string, 'ON' | 'OFF'>();
	private bucketPolicies = new Map<string, string>();
	private bucketPublicAccessBlock = new Map<string, PublicAccessBlockConfig>();
	private bucketOwnership = new Map<string, BucketObjectOwnership>();
	private bucketCors = new Map<string, string>();
	private bucketEncryption = new Map<string, string>();
	private bucketNotifications = new Map<string, string>();
	private bucketWebsites = new Map<string, BucketWebsiteConfig>();
	private bucketLogging = new Map<string, BucketLoggingConfig>();
	private bucketReplication = new Map<string, string>();
	private grants: BucketGrant[] = [
		{
			id: 'gnt_001',
			bucket: 'media-assets',
			granteeUserId: 'usr_002',
			action: 's3:GetObject',
			keyPrefix: 'images/',
			isActive: true,
			createdBy: 'usr_001',
			note: 'Read-only access to images folder',
			createdAt: isoAgo(10),
			updatedAt: isoAgo(10)
		},
		{
			id: 'gnt_002',
			bucket: 'media-assets',
			granteeUserId: 'usr_052', // dummy user
			action: 's3:ListBucket',
			keyPrefix: 'images/',
			isActive: true,
			createdBy: 'usr_001',
			note: 'List access to images folder',
			createdAt: isoAgo(10),
			updatedAt: isoAgo(10)
		}
	];

	async healthCheck(): Promise<boolean> {
		await delay(100);
		return true;
	}

	// ── Server ─────────────────────────────────────────────────────────────
	async getConfig(): Promise<ServerConfig> {
		await delay();
		return {
			region: 'us-east-1',
			devMode: true,
			publicBaseUrl: 'mock://localhost',
			limits: {
				s3MaxKeys: 1000,
				s3DeleteObjects: 1000,
				managementObjectListLimit: 1000,
				managementActivityLimit: 500
			}
		};
	}

	async listActivity(opts?: ListActivityOptions): Promise<ActivityItem[]> {
		await delay();
		const limit = opts?.limit ?? 10;
		const activity = [
			...this.objects.map(
				(object, index): ActivityItem => ({
					id: `act_put_${object.id}`,
					action: 'put_object',
					bucket: object.bucketName,
					key: object.key,
					size: object.size,
					etag: object.etag,
					actorUserId: index % 2 === 0 ? 'usr_001' : 'usr_002',
					createdAt: object.createdAt
				})
			),
			...this.buckets.map(
				(bucket): ActivityItem => ({
					id: `act_bucket_${bucket.name}`,
					action: 'create_bucket',
					bucket: bucket.name,
					actorUserId: bucket.ownerId,
					createdAt: bucket.createdAt
				})
			),
			{
				id: 'act_delete_old_log',
				action: 'delete_object',
				bucket: 'logs',
				key: 'access/2026-04-16.log',
				actorUserId: 'usr_001',
				createdAt: isoAgo(1)
			}
		] satisfies ActivityItem[];
		const filtered = activity
			.filter((item) => !opts?.bucket || item.bucket === opts.bucket)
			.filter((item) => !opts?.action || item.action === opts.action)
			.sort((a, b) => b.createdAt.localeCompare(a.createdAt));

		return filtered.slice(0, limit);
	}

	// ── Buckets ────────────────────────────────────────────────────────────
	async listBuckets(): Promise<Bucket[]> {
		await delay();
		return this.buckets.map((bucket) => this.summarizeBucket(bucket));
	}

	async getBucket(name: string): Promise<Bucket> {
		await delay();
		const bucket = this.buckets.find((b) => b.name === name);
		if (!bucket) throw new Error(`Bucket "${name}" not found`);
		return this.summarizeBucket(bucket);
	}

	async createBucket(name: string): Promise<Bucket> {
		await delay();
		if (this.buckets.some((b) => b.name === name)) {
			throw new Error(`Bucket "${name}" already exists`);
		}
		const bucket: Bucket = {
			name,
			ownerId: 'usr_001',
			createdAt: isoNow(),
			objectCount: 0,
			totalObjectBytes: 0
		};
		this.buckets.push(bucket);
		return bucket;
	}

	async deleteBucket(name: string): Promise<void> {
		await delay();
		const idx = this.buckets.findIndex((b) => b.name === name);
		if (idx === -1) throw new Error(`Bucket "${name}" not found`);
		this.buckets.splice(idx, 1);
		this.objects = this.objects.filter((o) => o.bucketName !== name);
		this.shareLinks.removeBucket(name);
	}

	async emptyBucket(name: string): Promise<void> {
		await delay();
		if (!this.buckets.some((b) => b.name === name)) {
			throw new Error(`Bucket "${name}" not found`);
		}
		this.objects = this.objects.filter((o) => o.bucketName !== name);
	}

	// ── Objects ────────────────────────────────────────────────────────────
	async listObjects(bucket: string, opts?: ListObjectsOptions): Promise<ObjectListing> {
		await delay();

		const prefix = opts?.prefix ?? '';
		const delimiter = opts?.delimiter ?? '';
		const startAfter = opts?.startAfter ?? '';
		const maxKeys = opts?.maxKeys ?? 1000;

		let filtered = this.objects
			.filter((o) => o.bucketName === bucket)
			.filter((o) => o.key.startsWith(prefix))
			.filter((o) => o.key > startAfter)
			.sort((a, b) => a.key.localeCompare(b.key));

		const commonPrefixes: string[] = [];

		if (delimiter) {
			const directObjects: StorageObject[] = [];
			const seenPrefixes = new Set<string>();

			for (const obj of filtered) {
				const rest = obj.key.slice(prefix.length);
				const delimIdx = rest.indexOf(delimiter);
				if (delimIdx >= 0) {
					const cp = prefix + rest.slice(0, delimIdx + 1);
					if (!seenPrefixes.has(cp)) {
						seenPrefixes.add(cp);
						commonPrefixes.push(cp);
					}
				} else {
					directObjects.push(obj);
				}
			}

			filtered = directObjects;
		}

		const isTruncated = filtered.length > maxKeys;
		const objects = filtered.slice(0, maxKeys);
		const nextStartAfter = isTruncated ? (objects[objects.length - 1]?.key ?? null) : null;

		return { objects, isTruncated, nextStartAfter, commonPrefixes };
	}

	async deleteObject(bucket: string, key: string): Promise<void> {
		await delay();
		const idx = this.objects.findIndex((o) => o.bucketName === bucket && o.key === key);
		if (idx === -1) throw new Error(`Object "${key}" not found in bucket "${bucket}"`);
		this.objects.splice(idx, 1);
	}

	getObjectUrl(bucket: string, key: string): string {
		return `mock://localhost/${bucket}/${key}`;
	}

	async getDriveDownloadUrl(): Promise<string> {
		throw new Error('Google Drive is unavailable in demo mode');
	}

	async createPublicObjectUrl(
		bucket: string,
		key: string,
		options?: PublicObjectUrlOptions
	): Promise<PublicObjectUrl> {
		await delay();
		if (!this.objects.some((object) => object.bucketName === bucket && object.key === key)) {
			throw new Error(`Object "${key}" not found in bucket "${bucket}"`);
		}

		const seconds = options?.expiresInSeconds ?? 3600;
		if (!Number.isSafeInteger(seconds) || seconds <= 0 || seconds > 86400) {
			throw new Error('expires_in_seconds exceeds maximum TTL or is invalid');
		}
		const expiresAt = new Date(Date.now() + seconds * 1000).toISOString();
		const dispositionQuery = options?.responseContentDisposition
			? `&response-content-disposition=${encodeURIComponent(options.responseContentDisposition)}`
			: '';
		return {
			url:
				this.getObjectUrl(bucket, key) +
				`?expires=${Math.floor((Date.now() + seconds * 1000) / 1000)}&signature=mock-signature${dispositionQuery}`,
			expiresAt,
			cacheControl: `public, max-age=${seconds}, must-revalidate`
		};
	}

	async uploadObject(req: UploadObjectRequest, options?: UploadObjectOptions): Promise<void> {
		throwIfUploadAborted(options?.signal);
		if (!this.buckets.some((b) => b.name === req.bucket)) {
			throw new Error(`Bucket "${req.bucket}" not found`);
		}

		const size = mockUploadBodySize(req.body);
		const fileName = req.fileName ?? req.key.split('/').filter(Boolean).pop() ?? req.key;
		const report = (loadedBytes: number) => {
			options?.onProgress?.({
				bucket: req.bucket,
				key: req.key,
				fileName,
				loadedBytes,
				totalBytes: size,
				percent: size === 0 ? 100 : Math.min(100, (loadedBytes / size) * 100),
				phase: loadedBytes >= size ? 'done' : 'single'
			});
		};

		report(0);
		await delay(120);
		throwIfUploadAborted(options?.signal);
		report(Math.floor(size / 2));
		await delay(180);
		throwIfUploadAborted(options?.signal);
		report(size);

		const now = isoNow();
		const obj: StorageObject = {
			id: randomId(),
			bucketName: req.bucket,
			key: req.key,
			size,
			etag: `"${randomId().slice(0, 12)}"`,
			contentType: req.contentType ?? 'application/octet-stream',
			createdAt: now,
			updatedAt: now
		};

		// Replace if same key exists
		this.objects = this.objects.filter((o) => !(o.bucketName === req.bucket && o.key === req.key));
		this.objects.push(obj);
	}

	async headObject(bucket: string, key: string): Promise<ObjectMetadata> {
		await delay();
		const obj = this.objects.find((o) => o.bucketName === bucket && o.key === key);
		if (!obj) throw new Error(`Object "${key}" not found in bucket "${bucket}"`);
		return {
			key: obj.key,
			bucketName: obj.bucketName,
			size: obj.size,
			etag: obj.etag,
			contentType: obj.contentType,
			storageClass: 'STANDARD',
			lastModified: obj.updatedAt
		};
	}

	async listBucketsS3(): Promise<S3BucketList> {
		await delay();
		return {
			owner: {
				id: 'usr_001',
				displayName: 'Mock Admin'
			},
			buckets: this.buckets.map((bucket) => ({
				name: bucket.name,
				createdAt: bucket.createdAt
			}))
		};
	}

	async headBucketS3(name: string): Promise<HeadBucketResult> {
		await delay();
		const exists = this.buckets.some((bucket) => bucket.name === name);
		return { exists, status: exists ? 200 : 404 };
	}

	async deleteEmptyBucketS3(name: string): Promise<void> {
		await delay();
		const bucketIndex = this.buckets.findIndex((bucket) => bucket.name === name);
		if (bucketIndex === -1) throw new Error(`Bucket "${name}" not found`);
		if (this.objects.some((object) => object.bucketName === name)) {
			throw new Error(`Bucket "${name}" is not empty`);
		}
		this.buckets.splice(bucketIndex, 1);
	}

	async getBucketLocation(name: string): Promise<BucketLocation> {
		await delay();
		if (!this.buckets.some((bucket) => bucket.name === name)) {
			throw new Error(`Bucket "${name}" not found`);
		}
		return { bucket: name, region: 'us-east-1' };
	}

	async listObjectsV1(bucket: string, opts?: ListObjectsV1Options): Promise<ObjectListingV1> {
		const listing = await this.listObjects(bucket, {
			prefix: opts?.prefix,
			startAfter: opts?.marker,
			maxKeys: opts?.maxKeys,
			delimiter: opts?.delimiter
		});

		return {
			objects: listing.objects,
			commonPrefixes: listing.commonPrefixes,
			isTruncated: listing.isTruncated,
			nextMarker: listing.nextStartAfter
		};
	}

	async copyObject(data: CopyObjectRequest): Promise<CopyObjectResult> {
		await delay();
		const source = this.objects.find(
			(object) => object.bucketName === data.sourceBucket && object.key === data.sourceKey
		);
		if (!source) {
			throw new Error(`Object "${data.sourceKey}" not found in bucket "${data.sourceBucket}"`);
		}
		if (!this.buckets.some((bucket) => bucket.name === data.destinationBucket)) {
			throw new Error(`Bucket "${data.destinationBucket}" not found`);
		}

		const now = isoNow();
		const copied: StorageObject = {
			...source,
			id: randomId(),
			bucketName: data.destinationBucket,
			key: data.destinationKey,
			contentType:
				data.metadataDirective === 'REPLACE' && data.contentType
					? data.contentType
					: source.contentType,
			createdAt: now,
			updatedAt: now
		};
		this.objects = this.objects.filter(
			(object) => !(object.bucketName === copied.bucketName && object.key === copied.key)
		);
		this.objects.push(copied);

		return { etag: copied.etag, lastModified: copied.updatedAt };
	}

	async deleteObjects(bucket: string, keys: string[], quiet = false): Promise<DeleteObjectsResult> {
		await delay();
		if (keys.length > 1000) throw new Error('DeleteObjects supports at most 1000 keys per request');
		const keySet = new Set(keys);
		const deleted = this.objects
			.filter((object) => object.bucketName === bucket && keySet.has(object.key))
			.map((object) => object.key);

		this.objects = this.objects.filter(
			(object) => object.bucketName !== bucket || !keySet.has(object.key)
		);

		return { deleted: quiet ? [] : deleted };
	}

	// ── Keys ──────────────────────────────────────────────────────────────
	async listKeys(): Promise<AccessKey[]> {
		await delay();
		return [...this.keys];
	}

	async createKey(data: CreateKeyRequest): Promise<CreateKeyResponse> {
		await delay();
		const key: AccessKey = {
			id: randomId(),
			displayName: data.displayName,
			accessKeyId: `AKFBS${String(this.keys.length + 1).padStart(4, '0')}`,
			sigV4AccessKeyId: `FBSK${String(this.keys.length + 1).padStart(4, '0')}`,
			role: data.role,
			isActive: true,
			createdAt: isoNow(),
			updatedAt: isoNow()
		};
		this.keys.push(key);
		return {
			key,
			bearerToken: `AKFBS${safeRandomId().replace(/-/g, '').slice(0, 20)}.${safeRandomId().replace(/-/g, '')}`,
			sigV4: {
				accessKeyId: key.sigV4AccessKeyId,
				secretKey: `fbs_${safeRandomId().replace(/-/g, '')}`
			}
		};
	}

	async updateKey(id: string, data: UpdateKeyRequest): Promise<AccessKey> {
		await delay();
		const key = this.keys.find((k) => k.id === id);
		if (!key) throw new Error(`Key "${id}" not found`);
		if (data.displayName !== undefined) key.displayName = data.displayName;
		if (data.isActive !== undefined) key.isActive = data.isActive;
		key.updatedAt = isoNow();
		return { ...key };
	}

	async deleteKey(id: string): Promise<void> {
		await delay();
		const idx = this.keys.findIndex((k) => k.id === id);
		if (idx === -1) throw new Error(`Key "${id}" not found`);
		this.keys.splice(idx, 1);
	}

	// ── Metrics ───────────────────────────────────────────────────────────
	async getMetrics(): Promise<DashboardMetrics> {
		await delay();
		return {
			totalBuckets: this.buckets.length,
			totalObjects: this.objects.length,
			totalStorageBytes: this.objects.reduce((sum, o) => sum + o.size, 0),
			totalKeys: this.keys.length,
			activeKeys: this.keys.filter((key) => key.isActive).length,
			recentUploads: [...this.objects]
				.sort((a, b) => b.createdAt.localeCompare(a.createdAt))
				.slice(0, 5)
		};
	}

	// ── Grants (mini-IAM) ────────────────────────────────────────────────
	async listBucketGrants(bucket: string): Promise<BucketGrant[]> {
		await delay();
		return this.grants.filter((g) => g.bucket === bucket);
	}

	async createBucketGrants(bucket: string, req: CreateBucketGrantRequest): Promise<BucketGrant[]> {
		await delay();
		if (!this.buckets.some((item) => item.name === bucket)) throw new Error('Bucket not found');
		const returned = createMockGrantBatch(this.grants, this.keys, bucket, req);
		this.grants = mergeGrants(this.grants, returned);
		return returned.map((grant) => ({ ...grant }));
	}

	async updateBucketGrant(
		bucket: string,
		id: string,
		req: UpdateBucketGrantRequest
	): Promise<BucketGrant> {
		await delay();
		const grant = this.grants.find((g) => g.bucket === bucket && g.id === id);
		if (!grant) throw new Error(`Grant "${id}" not found`);
		if (req.keyPrefix !== undefined) grant.keyPrefix = req.keyPrefix;
		if (req.isActive !== undefined) grant.isActive = req.isActive;
		if (req.note !== undefined) grant.note = req.note;
		grant.updatedAt = isoNow();
		return { ...grant };
	}

	async deleteBucketGrant(bucket: string, id: string): Promise<void> {
		await delay();
		const idx = this.grants.findIndex((g) => g.bucket === bucket && g.id === id);
		if (idx === -1) throw new Error(`Grant "${id}" not found`);
		this.grants.splice(idx, 1);
	}

	async listMyGrants(): Promise<BucketGrant[]> {
		await delay();
		return this.grants.filter((g) => g.granteeUserId === 'usr_001'); // Assume we are usr_001 in mock mode
	}

	async transferBucketOwnership(bucket: string, newOwnerUserId: string): Promise<Bucket> {
		await delay();
		const b = this.buckets.find((x) => x.name === bucket);
		if (!b) throw new Error(`Bucket "${bucket}" not found`);
		b.ownerId = newOwnerUserId;
		return this.summarizeBucket(b);
	}

	async getBucketVersioning(bucket: string): Promise<BucketVersioningStatus> {
		await delay(80);
		return this.bucketVersioning.get(bucket) ?? '';
	}

	async putBucketVersioning(bucket: string, status: 'Enabled' | 'Suspended'): Promise<void> {
		await delay(80);
		const lock = this.bucketObjectLock.get(bucket);
		if (lock?.enabled && status === 'Suspended') {
			throw new Error('Cannot suspend versioning while Object Lock is enabled');
		}
		this.bucketVersioning.set(bucket, status);
	}

	async getBucketTagging(bucket: string): Promise<S3Tag[]> {
		await delay(80);
		return structuredClone(this.bucketTags.get(bucket) ?? []);
	}

	async putBucketTagging(bucket: string, tags: S3Tag[]): Promise<void> {
		await delay(80);
		this.bucketTags.set(bucket, structuredClone(tags));
	}

	async deleteBucketTagging(bucket: string): Promise<void> {
		await delay(80);
		this.bucketTags.delete(bucket);
	}

	async getBucketObjectLock(bucket: string): Promise<BucketObjectLockConfig> {
		await delay(80);
		return structuredClone(this.bucketObjectLock.get(bucket) ?? { enabled: false });
	}

	async putBucketObjectLock(bucket: string, config: BucketObjectLockConfig): Promise<void> {
		await delay(80);
		if (this.bucketVersioning.get(bucket) !== 'Enabled') {
			throw new Error('Enable versioning before enabling Object Lock');
		}
		this.bucketObjectLock.set(bucket, { ...config, enabled: true });
	}

	async getBucketLifecycleXml(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketLifecycle.get(bucket) ?? null;
	}

	async putBucketLifecycleXml(bucket: string, xml: string): Promise<void> {
		await delay(80);
		this.bucketLifecycle.set(bucket, xml);
	}

	async deleteBucketLifecycle(bucket: string): Promise<void> {
		await delay(80);
		this.bucketLifecycle.delete(bucket);
	}

	async listObjectVersions(bucket: string, prefix = ''): Promise<ObjectVersionItem[]> {
		await delay(80);
		return this.objects
			.filter((o) => o.bucketName === bucket && o.key.startsWith(prefix))
			.map((o) => ({
				key: o.key,
				versionId: 'null',
				isLatest: true,
				isDeleteMarker: false,
				lastModified: o.updatedAt,
				etag: o.etag,
				size: o.size,
				storageClass: 'STANDARD'
			}));
	}

	async getObjectTagging(bucket: string, key: string): Promise<S3Tag[]> {
		await delay(80);
		return structuredClone(this.objectTags.get(`${bucket}/${key}`) ?? []);
	}

	async putObjectTagging(bucket: string, key: string, tags: S3Tag[]): Promise<void> {
		await delay(80);
		this.objectTags.set(`${bucket}/${key}`, structuredClone(tags));
	}

	async deleteObjectTagging(bucket: string, key: string): Promise<void> {
		await delay(80);
		this.objectTags.delete(`${bucket}/${key}`);
	}

	async putObjectLegalHold(bucket: string, key: string, status: 'ON' | 'OFF'): Promise<void> {
		await delay(80);
		this.objectLegalHold.set(`${bucket}/${key}`, status);
	}

	async getBucketPolicy(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketPolicies.get(bucket) ?? null;
	}

	async putBucketPolicy(bucket: string, policyJson: string): Promise<void> {
		await delay(80);
		this.bucketPolicies.set(bucket, policyJson);
	}

	async deleteBucketPolicy(bucket: string): Promise<void> {
		await delay(80);
		this.bucketPolicies.delete(bucket);
	}

	async getPublicAccessBlock(bucket: string): Promise<PublicAccessBlockConfig> {
		await delay(80);
		return (
			this.bucketPublicAccessBlock.get(bucket) ?? {
				blockPublicAcls: false,
				ignorePublicAcls: false,
				blockPublicPolicy: false,
				restrictPublicBuckets: false
			}
		);
	}

	async putPublicAccessBlock(bucket: string, config: PublicAccessBlockConfig): Promise<void> {
		await delay(80);
		this.bucketPublicAccessBlock.set(bucket, { ...config });
	}

	async getBucketOwnershipControls(bucket: string): Promise<BucketObjectOwnership> {
		await delay(80);
		return this.bucketOwnership.get(bucket) ?? 'BucketOwnerEnforced';
	}

	async putBucketOwnershipControls(
		bucket: string,
		ownership: 'BucketOwnerEnforced' | 'BucketOwnerPreferred' | 'ObjectWriter'
	): Promise<void> {
		await delay(80);
		this.bucketOwnership.set(bucket, ownership);
	}

	async getBucketCorsXml(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketCors.get(bucket) ?? null;
	}

	async putBucketCorsXml(bucket: string, xml: string): Promise<void> {
		await delay(80);
		this.bucketCors.set(bucket, xml);
	}

	async deleteBucketCors(bucket: string): Promise<void> {
		await delay(80);
		this.bucketCors.delete(bucket);
	}

	async getBucketEncryption(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketEncryption.get(bucket) ?? null;
	}

	async putBucketEncryption(bucket: string, algorithm: 'AES256'): Promise<void> {
		await delay(80);
		this.bucketEncryption.set(bucket, algorithm);
	}

	async deleteBucketEncryption(bucket: string): Promise<void> {
		await delay(80);
		this.bucketEncryption.delete(bucket);
	}

	async getBucketNotificationXml(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketNotifications.get(bucket) ?? null;
	}

	async putBucketNotificationXml(bucket: string, xml: string): Promise<void> {
		await delay(80);
		if (!xml.trim()) {
			this.bucketNotifications.delete(bucket);
		} else {
			this.bucketNotifications.set(bucket, xml);
		}
	}

	async getBucketWebsite(bucket: string): Promise<BucketWebsiteConfig | null> {
		await delay(80);
		return structuredClone(this.bucketWebsites.get(bucket) ?? null);
	}

	async putBucketWebsite(bucket: string, config: BucketWebsiteConfig): Promise<void> {
		await delay(80);
		this.bucketWebsites.set(bucket, { ...config });
	}

	async deleteBucketWebsite(bucket: string): Promise<void> {
		await delay(80);
		this.bucketWebsites.delete(bucket);
	}

	async getBucketLogging(bucket: string): Promise<BucketLoggingConfig | null> {
		await delay(80);
		return structuredClone(this.bucketLogging.get(bucket) ?? null);
	}

	async putBucketLogging(bucket: string, config: BucketLoggingConfig | null): Promise<void> {
		await delay(80);
		if (!config || !config.targetBucket.trim()) {
			this.bucketLogging.delete(bucket);
		} else {
			this.bucketLogging.set(bucket, { ...config });
		}
	}

	async getBucketReplicationXml(bucket: string): Promise<string | null> {
		await delay(80);
		return this.bucketReplication.get(bucket) ?? null;
	}

	async putBucketReplicationXml(bucket: string, xml: string): Promise<void> {
		await delay(80);
		this.bucketReplication.set(bucket, xml);
	}

	async deleteBucketReplication(bucket: string): Promise<void> {
		await delay(80);
		this.bucketReplication.delete(bucket);
	}

	private summarizeBucket(bucket: Bucket): Bucket {
		const objects = this.objects.filter((object) => object.bucketName === bucket.name);
		return {
			...bucket,
			objectCount: objects.length,
			totalObjectBytes: objects.reduce((sum, object) => sum + object.size, 0)
		};
	}
}

function mockUploadBodySize(body: Blob | ArrayBuffer | string): number {
	if (body instanceof Blob) {
		return body.size;
	}
	if (body instanceof ArrayBuffer) {
		return body.byteLength;
	}
	return new TextEncoder().encode(body).length;
}

function throwIfUploadAborted(signal: AbortSignal | undefined): void {
	if (!signal?.aborted) return;
	if (signal.reason instanceof Error) {
		throw signal.reason;
	}
	throw new DOMException('Upload cancelled', 'AbortError');
}
