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
	UploadProgress,
	UploadObjectRequest,
	BucketGrant,
	CreateBucketGrantRequest,
	UpdateBucketGrantRequest
} from '$lib/types/api';
import type {
	ActivityAction,
	CreateShareLinkRequest,
	GrantAction,
	ShareLink
} from '$lib/types/api';
import { ShareLinksApi } from './share-links';
import { S3RequestError } from './s3-error';
import {
	readDriveDownload,
	readDriveUpload,
	startDriveUpload,
	uploadToDrive
} from './drive-transfer';
import { completeMultipartUpload } from './multipart-completion';
import { sha256Base64, sha256Hex } from '$lib/utils/crypto';
import {
	buildBucketEncryptionXml,
	buildBucketLoggingXml,
	buildBucketVersioningXml,
	buildBucketWebsiteXml,
	buildCompleteMultipartUploadXml,
	buildDeleteObjectsXml,
	buildLegalHoldXml,
	buildObjectLockConfigXml,
	buildOwnershipControlsXml,
	buildPublicAccessBlockXml,
	buildTaggingXml,
	parseBucketEncryption,
	parseBucketLocation,
	parseBucketLogging,
	parseBucketVersioning,
	parseBucketWebsite,
	parseCopyObjectResult,
	parseDeleteObjectsResult,
	parseInitiateMultipartUploadResult,
	parseListBuckets,
	parseListObjectsV1,
	parseListObjectVersions,
	parseObjectLockConfig,
	parseOwnershipControls,
	parsePublicAccessBlock,
	parseTagging
} from '$lib/utils/s3-xml';

const DEFAULT_MULTIPART_THRESHOLD_BYTES = 8 * 1024 * 1024;
const DEFAULT_MULTIPART_PART_SIZE_BYTES = 8 * 1024 * 1024;
const DEFAULT_MULTIPART_CONCURRENCY = 3;

/**
 * fbs-core API client.
 *
 * Uses the Management API for admin dashboard reads and key management,
 * while keeping S3-compatible endpoints for bucket creation and object deletion.
 */
export class FbsApiClient implements FbsClient {
	private shareLinks = new ShareLinksApi(
		(path, init) => this.managementFetch(path, init),
		(res, fallback) => this.throwManagementError(res, fallback)
	);

	createShareLink(req: CreateShareLinkRequest): Promise<ShareLink> {
		return this.shareLinks.create(req);
	}

	listShareLinks(bucket?: string): Promise<ShareLink[]> {
		return this.shareLinks.list(bucket);
	}

	deleteShareLink(code: string): Promise<void> {
		return this.shareLinks.remove(code);
	}
	constructor(
		private baseUrl: string,
		private token: string
	) {}

	private get authHeaders(): Record<string, string> {
		if (this.token) {
			return { Authorization: `Bearer ${this.token}` };
		}
		return {};
	}

	private async s3Fetch(path: string, init?: RequestInit): Promise<Response> {
		const url = `${this.baseUrl.replace(/\/$/, '')}${path}`;
		return fetch(url, {
			...init,
			headers: {
				...this.authHeaders,
				...(init?.headers ?? {})
			}
		});
	}

	private async managementFetch(path: string, init?: RequestInit): Promise<Response> {
		return this.s3Fetch(`/api/management${path}`, {
			...init,
			headers: {
				Accept: 'application/json',
				...(init?.body ? { 'Content-Type': 'application/json' } : {}),
				...(init?.headers ?? {})
			}
		});
	}

	/** Throw a user-friendly error from an S3 XML error response */
	private async throwS3Error(res: Response, fallback: string): Promise<never> {
		const text = await res.text().catch(() => '');
		throw new S3RequestError(res.status, text, fallback);
	}

	private async throwManagementError(res: Response, fallback: string): Promise<never> {
		const message = await readManagementErrorMessage(res);
		throw new Error(message || `${fallback} (HTTP ${res.status})`);
	}

	// ── Health ─────────────────────────────────────────────────────────────
	async healthCheck(): Promise<boolean> {
		try {
			const url = `${this.baseUrl.replace(/\/$/, '')}/healthz`;
			const res = await fetch(url, { method: 'GET' });
			return res.ok;
		} catch {
			return false;
		}
	}

	// ── Server (Management API) ───────────────────────────────────────────
	async getConfig(): Promise<ServerConfig> {
		const res = await this.managementFetch('/config');
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to load server config');
		}

		const body = (await res.json()) as ManagementConfigResponse;
		return mapConfig(body);
	}

	async listActivity(opts?: ListActivityOptions): Promise<ActivityItem[]> {
		const params = new URLSearchParams();
		if (opts?.bucket) params.set('bucket', opts.bucket);
		if (opts?.action) params.set('action', opts.action);
		if (opts?.limit) params.set('limit', String(opts.limit));

		const query = params.toString();
		const res = await this.managementFetch(`/activity${query ? `?${query}` : ''}`);
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to load activity');
		}

		const body = (await res.json()) as ManagementActivityResponse;
		return body.activity.map(mapActivity);
	}

	// ── Buckets (S3) ──────────────────────────────────────────────────────

	/** S3 CreateBucket: PUT /{bucket} */
	async createBucket(name: string): Promise<Bucket> {
		const res = await this.s3Fetch(`/${encodeBucketName(name)}`, { method: 'PUT' });

		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to create bucket');
		}

		return {
			name,
			ownerId: '',
			createdAt: new Date().toISOString(),
			objectCount: 0,
			totalObjectBytes: 0
		};
	}

	/**
	 * Check if a bucket exists by issuing a zero-key ListObjectsV2 call.
	 * Returns true if the bucket exists, false if it 404s.
	 */
	async bucketExists(name: string): Promise<boolean> {
		try {
			const res = await this.s3Fetch(`/${encodeBucketName(name)}?list-type=2&max-keys=0`);
			return res.ok;
		} catch {
			return false;
		}
	}

	async listBuckets(): Promise<Bucket[]> {
		const res = await this.managementFetch('/buckets');
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to list buckets');
		}

		const body = (await res.json()) as ManagementBucketsResponse;
		return body.buckets.map(mapBucket);
	}

	async getBucket(name: string): Promise<Bucket> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(name)}`);
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to load bucket');
		}

		const body = (await res.json()) as ManagementBucketSummaryResponse;
		return mapBucket(body.bucket);
	}

	async deleteBucket(name: string): Promise<void> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(name)}`, {
			method: 'DELETE'
		});

		if (!res.ok && res.status !== 204) {
			await this.throwManagementError(res, 'Failed to delete bucket');
		}
	}

	async emptyBucket(name: string): Promise<void> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(name)}/empty`, {
			method: 'POST'
		});

		if (!res.ok && res.status !== 204) {
			await this.throwManagementError(res, 'Failed to empty bucket');
		}
	}

	// ── Objects ──────────────────────────────────────────────────────────

	/** Management object list with prefix/delimiter cursor semantics */
	async listObjects(bucket: string, opts?: ListObjectsOptions): Promise<ObjectListing> {
		const params = new URLSearchParams();
		if (opts?.prefix) params.set('prefix', opts.prefix);
		if (opts?.startAfter) params.set('cursor', opts.startAfter);
		if (opts?.maxKeys) params.set('limit', String(opts.maxKeys));
		if (opts?.delimiter) params.set('delimiter', opts.delimiter);

		const query = params.toString();
		const res = await this.managementFetch(
			`/buckets/${encodeBucketName(bucket)}/objects${query ? `?${query}` : ''}`
		);

		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to list objects');
		}

		const body = (await res.json()) as ManagementObjectsResponse;
		return {
			objects: body.objects.map((object) => mapObject(body.bucket, object)),
			commonPrefixes: body.common_prefixes,
			isTruncated: body.is_truncated,
			nextStartAfter: body.next_cursor || null
		};
	}

	/** S3 DeleteObject: DELETE /{bucket}/{key} */
	async deleteObject(bucket: string, key: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}`, {
			method: 'DELETE'
		});

		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete object');
		}
	}

	/** Build a direct download URL for an object via the S3 endpoint */
	getObjectUrl(bucket: string, key: string): string {
		return `${this.baseUrl.replace(/\/$/, '')}/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}`;
	}

	async getDriveDownloadUrl(bucket: string, key: string): Promise<string> {
		const query = new URLSearchParams({ bucket, key });
		const res = await this.managementFetch(`/drive/download?${query}`);
		if (res.status === 204) {
			throw new Error('This object is no longer on Google Drive. Refresh the list and try again.');
		}
		if (!res.ok) await this.throwManagementError(res, 'Failed to start Google Drive download');
		return readDriveDownload(await res.json());
	}

	async createPublicObjectUrl(
		bucket: string,
		key: string,
		options?: PublicObjectUrlOptions
	): Promise<PublicObjectUrl> {
		const res = await this.managementFetch(
			`/buckets/${encodeBucketName(bucket)}/objects/${encodeObjectKeyPath(key)}/public-url`,
			{
				method: 'POST',
				body: JSON.stringify({
					expires_in_seconds: options?.expiresInSeconds,
					response_content_disposition: options?.responseContentDisposition
				})
			}
		);

		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to create public object URL');
		}

		const body = (await res.json()) as ManagementPublicObjectUrlResponse;
		return {
			url: body.url,
			expiresAt: body.expires_at,
			cacheControl: body.cache_control
		};
	}

	/** Use the optional Drive session or choose an S3 upload by object size. */
	async uploadObject(req: UploadObjectRequest, options?: UploadObjectOptions): Promise<void> {
		const body = toUploadBlob(req.body, req.contentType);
		if (body && (await this.tryDriveUpload(req, body, options))) return;
		const threshold = options?.multipartThresholdBytes ?? DEFAULT_MULTIPART_THRESHOLD_BYTES;

		if (!body || body.size <= threshold) {
			await this.putObject(req, options);
			return;
		}

		await this.uploadMultipartObject(req, body, options);
	}

	private async tryDriveUpload(
		req: UploadObjectRequest,
		file: Blob,
		options?: UploadObjectOptions
	): Promise<boolean> {
		const contentType = req.contentType ?? (file.type || 'application/octet-stream');
		const signal = options?.signal;
		const request: RequestInit = {
			method: 'POST',
			body: JSON.stringify({
				bucket: req.bucket,
				key: req.key,
				size: file.size,
				content_type: contentType
			}),
			signal
		};
		const start = await startDriveUpload(
			() => this.managementFetch('/drive/uploads', request),
			signal
		);
		if (start.status === 204 || start.status === 404) return false;
		if (!start.ok) await this.throwManagementError(start, 'Failed to start Google Drive upload');

		const session = readDriveUpload(await start.json());
		const uploadPath = `/drive/uploads/${encodeURIComponent(session.id)}`;
		const report = (phase: UploadProgress['phase'], loadedBytes: number) => {
			reportUploadProgress(options, {
				bucket: req.bucket,
				key: req.key,
				fileName: req.fileName ?? keyFileName(req.key),
				loadedBytes,
				totalBytes: file.size,
				percent: file.size === 0 ? 100 : (loadedBytes / file.size) * 100,
				phase
			});
		};
		try {
			report('single', 0);
			await uploadToDrive(
				session.url,
				file,
				contentType,
				(bytes) => report('single', bytes),
				options?.signal
			);
		} catch (err) {
			// Cancel only before completion is sent. The server may have committed a lost response.
			await this.managementFetch(uploadPath, {
				method: 'DELETE',
				signal: AbortSignal.timeout(5000)
			}).catch(() => undefined);
			throw err;
		}

		await completeMultipartUpload(async () => {
			report('completing', file.size);
			const res = await this.managementFetch(`${uploadPath}/complete`, {
				method: 'POST',
				body: '{}',
				signal: options?.signal
			});
			if (!res.ok) await this.throwManagementError(res, 'Failed to finish Google Drive upload');
		}, options);
		report('done', file.size);
		return true;
	}

	private async putObject(
		req: UploadObjectRequest,
		options: UploadObjectOptions | undefined
	): Promise<void> {
		const contentType = req.contentType ?? 'application/octet-stream';
		const totalBytes = uploadBodySize(req.body);
		const fileName = req.fileName ?? keyFileName(req.key);

		reportUploadProgress(options, {
			bucket: req.bucket,
			key: req.key,
			fileName,
			loadedBytes: 0,
			totalBytes,
			percent: 0,
			phase: 'single'
		});

		const headers: Record<string, string> = {};
		if (req.contentType) {
			headers['Content-Type'] = contentType;
		}

		const res = await this.s3Fetch(
			`/${encodeBucketName(req.bucket)}/${encodeObjectKeyPath(req.key)}`,
			{
				method: 'PUT',
				headers,
				body: req.body,
				signal: options?.signal
			}
		);

		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to upload object');
		}

		reportUploadProgress(options, {
			bucket: req.bucket,
			key: req.key,
			fileName,
			loadedBytes: totalBytes,
			totalBytes,
			percent: 100,
			phase: 'done'
		});
	}

	private async uploadMultipartObject(
		req: UploadObjectRequest,
		body: Blob,
		options: UploadObjectOptions | undefined
	): Promise<void> {
		const contentType = req.contentType ?? 'application/octet-stream';
		const fileName = req.fileName ?? keyFileName(req.key);
		const partSize = Math.max(
			1,
			options?.partSizeBytes ?? DEFAULT_MULTIPART_PART_SIZE_BYTES,
			Math.ceil(body.size / 10000)
		);
		const concurrency = Math.max(1, options?.concurrency ?? DEFAULT_MULTIPART_CONCURRENCY);
		const partCount = Math.ceil(body.size / partSize);
		const uploadPath = `/${encodeBucketName(req.bucket)}/${encodeObjectKeyPath(req.key)}`;
		let uploadId: string | null = null;
		const partLoadedBytes = new Map<number, number>();
		const uploadedParts: Array<{ partNumber: number; etag: string }> = [];
		const partAbortController = new AbortController();
		const abortParts = () => partAbortController.abort();

		options?.signal?.addEventListener('abort', abortParts, { once: true });

		const report = (
			phase: 'initiating' | 'uploading_parts' | 'completing' | 'aborting' | 'done',
			partNumber?: number
		) => {
			const loadedBytes =
				phase === 'done'
					? body.size
					: Array.from(partLoadedBytes.values()).reduce((sum, value) => sum + value, 0);
			reportUploadProgress(options, {
				bucket: req.bucket,
				key: req.key,
				fileName,
				loadedBytes,
				totalBytes: body.size,
				percent: body.size === 0 ? 100 : Math.min(100, (loadedBytes / body.size) * 100),
				phase,
				partNumber,
				partCount
			});
		};

		try {
			throwIfAborted(options?.signal);
			report('initiating');

			const initiateRes = await this.s3Fetch(`${uploadPath}?uploads`, {
				method: 'POST',
				headers: { 'Content-Type': contentType },
				signal: options?.signal
			});
			if (!initiateRes.ok) {
				await this.throwS3Error(initiateRes, 'Failed to start multipart upload');
			}
			uploadId = parseInitiateMultipartUploadResult(await initiateRes.text()).uploadId;

			throwIfAborted(options?.signal);
			await this.uploadMultipartParts({
				body,
				contentType,
				uploadPath,
				uploadId,
				partSize,
				partCount,
				concurrency,
				signal: partAbortController.signal,
				onPartProgress: (partNumber, loadedBytes) => {
					partLoadedBytes.set(partNumber, loadedBytes);
					report('uploading_parts', partNumber);
				},
				onPartComplete: (partNumber, etag) => {
					partLoadedBytes.set(partNumber, partByteSize(body.size, partSize, partNumber));
					uploadedParts.push({ partNumber, etag });
					report('uploading_parts', partNumber);
				}
			});

			throwIfAborted(options?.signal);
			const completeQuery = new URLSearchParams({ uploadId });
			const completionBody = buildCompleteMultipartUploadXml(
				uploadedParts.sort((a, b) => a.partNumber - b.partNumber)
			);
			await completeMultipartUpload(async () => {
				report('completing');
				const completeRes = await this.s3Fetch(`${uploadPath}?${completeQuery.toString()}`, {
					method: 'POST',
					headers: { 'Content-Type': 'application/xml' },
					body: completionBody,
					signal: options?.signal
				});
				if (!completeRes.ok) {
					await this.throwS3Error(completeRes, 'Failed to complete multipart upload');
				}
			}, options);

			report('done');
		} catch (err) {
			partAbortController.abort();
			if (uploadId) {
				report('aborting');
				try {
					await this.abortMultipartUpload(uploadPath, uploadId);
				} catch {
					// Preserve the original upload error; abort is best-effort cleanup.
				}
			}
			throw err;
		} finally {
			options?.signal?.removeEventListener('abort', abortParts);
		}
	}

	private async uploadMultipartParts(params: {
		body: Blob;
		contentType: string;
		uploadPath: string;
		uploadId: string;
		partSize: number;
		partCount: number;
		concurrency: number;
		signal: AbortSignal;
		onPartProgress: (partNumber: number, loadedBytes: number) => void;
		onPartComplete: (partNumber: number, etag: string) => void;
	}): Promise<void> {
		let nextPartNumber = 1;

		const uploadNextPart = async (): Promise<void> => {
			while (nextPartNumber <= params.partCount) {
				throwIfAborted(params.signal);
				const partNumber = nextPartNumber;
				nextPartNumber += 1;
				const start = (partNumber - 1) * params.partSize;
				const end = Math.min(start + params.partSize, params.body.size);
				const partQuery = new URLSearchParams({
					partNumber: String(partNumber),
					uploadId: params.uploadId
				});
				const etag = await this.uploadPartWithProgress({
					path: `${params.uploadPath}?${partQuery.toString()}`,
					body: params.body.slice(start, end),
					contentType: params.contentType,
					signal: params.signal,
					onProgress: (loadedBytes) => params.onPartProgress(partNumber, loadedBytes)
				});
				params.onPartComplete(partNumber, etag);
			}
		};

		await Promise.all(
			Array.from({ length: Math.min(params.concurrency, params.partCount) }, () => uploadNextPart())
		);
	}

	private uploadPartWithProgress(params: {
		path: string;
		body: Blob;
		contentType: string;
		signal?: AbortSignal;
		onProgress?: (loadedBytes: number) => void;
	}): Promise<string> {
		return new Promise((resolve, reject) => {
			if (params.signal?.aborted) {
				reject(createAbortError());
				return;
			}

			const xhr = new XMLHttpRequest();
			const cleanup = () => {
				params.signal?.removeEventListener('abort', handleAbort);
			};
			const handleAbort = () => {
				xhr.abort();
			};

			xhr.open('PUT', `${this.baseUrl.replace(/\/$/, '')}${params.path}`);
			for (const [name, value] of Object.entries(this.authHeaders)) {
				xhr.setRequestHeader(name, value);
			}
			xhr.setRequestHeader('Content-Type', params.contentType);
			xhr.upload.onprogress = (event) => {
				if (event.lengthComputable) {
					params.onProgress?.(event.loaded);
				}
			};
			xhr.onload = () => {
				cleanup();
				if (xhr.status >= 200 && xhr.status < 300) {
					const etag = xhr.getResponseHeader('ETag');
					if (!etag) {
						reject(new Error('Upload part response did not include an ETag'));
						return;
					}
					resolve(etag);
					return;
				}

				reject(new S3RequestError(xhr.status, xhr.responseText, 'Failed to upload part'));
			};
			xhr.onerror = () => {
				cleanup();
				reject(new Error('Network error while uploading part'));
			};
			xhr.onabort = () => {
				cleanup();
				reject(createAbortError());
			};

			params.signal?.addEventListener('abort', handleAbort, { once: true });
			xhr.send(params.body);
		});
	}

	private async abortMultipartUpload(uploadPath: string, uploadId: string): Promise<void> {
		const abortQuery = new URLSearchParams({ uploadId });
		const res = await this.s3Fetch(`${uploadPath}?${abortQuery.toString()}`, { method: 'DELETE' });
		if (!res.ok && res.status !== 204 && res.status !== 404) {
			await this.throwS3Error(res, 'Failed to abort multipart upload');
		}
	}

	/** S3 HeadObject: HEAD /{bucket}/{key} */
	async headObject(bucket: string, key: string): Promise<ObjectMetadata> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}`, {
			method: 'HEAD',
			headers: { 'x-amz-checksum-mode': 'ENABLED' }
		});

		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to get object metadata');
		}

		const userMetadata: Record<string, string> = {};
		res.headers.forEach((value, headerName) => {
			const lower = headerName.toLowerCase();
			if (lower.startsWith('x-amz-meta-')) {
				userMetadata[lower.slice('x-amz-meta-'.length)] = value;
			}
		});

		const checksums = {
			crc32: res.headers.get('x-amz-checksum-crc32') ?? undefined,
			crc32c: res.headers.get('x-amz-checksum-crc32c') ?? undefined,
			crc64nvme: res.headers.get('x-amz-checksum-crc64nvme') ?? undefined,
			sha1: res.headers.get('x-amz-checksum-sha1') ?? undefined,
			sha256: res.headers.get('x-amz-checksum-sha256') ?? undefined
		};
		const hasChecksums = Object.values(checksums).some(Boolean);

		const lockMode = res.headers.get('x-amz-object-lock-mode');
		const legalHold = res.headers.get('x-amz-object-lock-legal-hold');
		const tagCountRaw = res.headers.get('x-amz-tagging-count');

		return {
			key,
			bucketName: bucket,
			size: Number(res.headers.get('content-length') ?? 0),
			etag: res.headers.get('etag') ?? '',
			contentType: res.headers.get('content-type') ?? 'application/octet-stream',
			contentEncoding: res.headers.get('content-encoding') ?? undefined,
			contentDisposition: res.headers.get('content-disposition') ?? undefined,
			contentLanguage: res.headers.get('content-language') ?? undefined,
			cacheControl: res.headers.get('cache-control') ?? undefined,
			expires: res.headers.get('expires') ?? undefined,
			storageClass: res.headers.get('x-amz-storage-class') ?? 'STANDARD',
			versionId: res.headers.get('x-amz-version-id') ?? undefined,
			taggingCount: tagCountRaw ? Number(tagCountRaw) : undefined,
			objectLockMode: lockMode === 'GOVERNANCE' || lockMode === 'COMPLIANCE' ? lockMode : undefined,
			objectLockRetainUntilDate:
				res.headers.get('x-amz-object-lock-retain-until-date') ?? undefined,
			objectLockLegalHold: legalHold === 'ON' || legalHold === 'OFF' ? legalHold : undefined,
			serverSideEncryption: res.headers.get('x-amz-server-side-encryption') ?? undefined,
			sseCustomerAlgorithm:
				res.headers.get('x-amz-server-side-encryption-customer-algorithm') ?? undefined,
			sseCustomerKeyMd5:
				res.headers.get('x-amz-server-side-encryption-customer-key-md5') ?? undefined,
			replicationStatus: res.headers.get('x-amz-replication-status') ?? undefined,
			checksums: hasChecksums ? checksums : undefined,
			userMetadata: Object.keys(userMetadata).length > 0 ? userMetadata : undefined,
			lastModified: res.headers.get('last-modified') ?? new Date().toISOString()
		};
	}

	async listBucketsS3(): Promise<S3BucketList> {
		const res = await this.s3Fetch('/');
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to list buckets');
		}

		return parseListBuckets(await res.text());
	}

	async headBucketS3(name: string): Promise<HeadBucketResult> {
		const res = await this.s3Fetch(`/${encodeBucketName(name)}`, { method: 'HEAD' });
		if (res.ok) {
			return { exists: true, status: res.status };
		}
		if (res.status === 404) {
			return { exists: false, status: 404 };
		}

		await this.throwS3Error(res, 'Failed to check bucket');
		throw new Error('Failed to check bucket');
	}

	async deleteEmptyBucketS3(name: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(name)}`, { method: 'DELETE' });
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete empty bucket');
		}
	}

	async getBucketLocation(name: string): Promise<BucketLocation> {
		const res = await this.s3Fetch(`/${encodeBucketName(name)}?location`);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to get bucket location');
		}

		return parseBucketLocation(await res.text(), name);
	}

	async listObjectsV1(bucket: string, opts?: ListObjectsV1Options): Promise<ObjectListingV1> {
		const params = new URLSearchParams();
		params.set('list-type', '1');
		if (opts?.prefix) params.set('prefix', opts.prefix);
		if (opts?.marker) params.set('marker', opts.marker);
		if (opts?.maxKeys) params.set('max-keys', String(opts.maxKeys));
		if (opts?.delimiter) params.set('delimiter', opts.delimiter);
		if (opts?.encodingType) params.set('encoding-type', opts.encodingType);

		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?${params.toString()}`);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to list objects');
		}

		return parseListObjectsV1(await res.text());
	}

	async copyObject(data: CopyObjectRequest): Promise<CopyObjectResult> {
		const headers: Record<string, string> = {
			'x-amz-copy-source': encodeCopySource(data.sourceBucket, data.sourceKey)
		};
		if (data.metadataDirective) {
			headers['x-amz-metadata-directive'] = data.metadataDirective;
		}
		if (data.metadataDirective === 'REPLACE') {
			if (data.contentType) headers['Content-Type'] = data.contentType;
			if (data.contentEncoding) headers['Content-Encoding'] = data.contentEncoding;
			if (data.contentDisposition) headers['Content-Disposition'] = data.contentDisposition;
			if (data.contentLanguage) headers['Content-Language'] = data.contentLanguage;
			if (data.cacheControl) headers['Cache-Control'] = data.cacheControl;
			if (data.expires) headers['Expires'] = data.expires;
			if (data.userMetadata) {
				for (const [k, v] of Object.entries(data.userMetadata)) {
					if (k.trim()) headers[`x-amz-meta-${k.trim().toLowerCase()}`] = v;
				}
			}
		}

		const res = await this.s3Fetch(
			`/${encodeBucketName(data.destinationBucket)}/${encodeObjectKeyPath(data.destinationKey)}`,
			{
				method: 'PUT',
				headers
			}
		);

		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to copy object');
		}

		return parseCopyObjectResult(await res.text());
	}

	async deleteObjects(bucket: string, keys: string[], quiet = false): Promise<DeleteObjectsResult> {
		if (keys.length === 0) return { deleted: [] };
		if (keys.length > 1000) {
			throw new Error('DeleteObjects supports at most 1000 keys per request');
		}

		const payload = buildDeleteObjectsXml(keys, quiet);
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?delete`, {
			method: 'DELETE',
			headers: {
				'Content-Type': 'application/xml',
				'X-Amz-Content-SHA256': await sha256Hex(payload)
			},
			body: payload
		});

		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to delete selected objects');
		}

		try {
			return parseDeleteObjectsResult(await res.text());
		} catch {
			throw new Error('Failed to delete selected objects');
		}
	}

	// ── Keys (Management API) ────────────────────────────────────────────
	async listKeys(): Promise<AccessKey[]> {
		const res = await this.managementFetch('/keys');
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to list keys');
		}

		const body = (await res.json()) as ManagementKeysResponse;
		return body.keys.map(mapKey);
	}

	async createKey(data: CreateKeyRequest): Promise<CreateKeyResponse> {
		const res = await this.managementFetch('/keys', {
			method: 'POST',
			body: JSON.stringify({
				display_name: data.displayName,
				role: data.role
			})
		});
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to create key');
		}

		const body = (await res.json()) as ManagementCreateKeyResponse;
		return {
			key: mapKey(body.key),
			bearerToken: body.bearer_token,
			sigV4: {
				accessKeyId: body.sigv4.access_key_id,
				secretKey: body.sigv4.secret_key
			}
		};
	}

	async updateKey(id: string, data: UpdateKeyRequest): Promise<AccessKey> {
		const body: ManagementUpdateKeyRequest = {};
		if (data.displayName !== undefined) body.display_name = data.displayName;
		if (data.isActive !== undefined) body.is_active = data.isActive;

		const res = await this.managementFetch(`/keys/${encodeURIComponent(id)}`, {
			method: 'PATCH',
			body: JSON.stringify(body)
		});

		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to update key');
		}

		const response = (await res.json()) as ManagementUpdateKeyResponse;
		return mapKey(response.key);
	}

	async deleteKey(id: string): Promise<void> {
		const res = await this.managementFetch(`/keys/${encodeURIComponent(id)}`, {
			method: 'DELETE'
		});

		if (!res.ok && res.status !== 204) {
			await this.throwManagementError(res, 'Failed to delete key');
		}
	}

	// ── Metrics (Management API) ─────────────────────────────────────────
	async getMetrics(): Promise<DashboardMetrics> {
		const res = await this.managementFetch('/metrics');
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to load metrics');
		}

		const body = (await res.json()) as ManagementMetricsResponse;
		return {
			totalBuckets: body.bucket_count,
			totalObjects: body.object_count,
			totalStorageBytes: body.total_object_bytes,
			totalKeys: body.user_count,
			activeKeys: body.active_user_count,
			recentUploads: []
		};
	}

	// ── Grants (mini-IAM) ────────────────────────────────────────────────
	async listBucketGrants(bucket: string): Promise<BucketGrant[]> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(bucket)}/grants`);
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to list bucket grants');
		}
		const body = (await res.json()) as ManagementGrantsResponse;
		return body.grants.map(mapGrant);
	}

	async createBucketGrants(bucket: string, req: CreateBucketGrantRequest): Promise<BucketGrant[]> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(bucket)}/grants`, {
			method: 'POST',
			body: JSON.stringify({
				grantee_user_id: req.granteeUserId,
				grantee_access_key_id: req.granteeAccessKeyId,
				actions: req.actions,
				key_prefix: req.keyPrefix,
				note: req.note
			})
		});
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to create grants');
		}
		const body = (await res.json()) as ManagementGrantsResponse;
		return body.grants.map(mapGrant);
	}

	async updateBucketGrant(
		bucket: string,
		id: string,
		req: UpdateBucketGrantRequest
	): Promise<BucketGrant> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(bucket)}/grants/${id}`, {
			method: 'PATCH',
			body: JSON.stringify({
				key_prefix: req.keyPrefix,
				is_active: req.isActive,
				note: req.note
			})
		});
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to update grant');
		}
		const body = (await res.json()) as ManagementGrantEnvelopeResponse;
		return mapGrant(body.grant);
	}

	async deleteBucketGrant(bucket: string, id: string): Promise<void> {
		const res = await this.managementFetch(`/buckets/${encodeBucketName(bucket)}/grants/${id}`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwManagementError(res, 'Failed to delete grant');
		}
	}

	async listMyGrants(): Promise<BucketGrant[]> {
		const res = await this.managementFetch('/grants/me');
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to list my grants');
		}
		const body = (await res.json()) as ManagementGrantsResponse;
		return body.grants.map(mapGrant);
	}

	async transferBucketOwnership(bucket: string, newOwnerUserId: string): Promise<Bucket> {
		const res = await this.managementFetch(
			`/buckets/${encodeBucketName(bucket)}/transfer-ownership`,
			{
				method: 'POST',
				body: JSON.stringify({
					new_owner_user_id: newOwnerUserId
				})
			}
		);
		if (!res.ok) {
			await this.throwManagementError(res, 'Failed to transfer bucket ownership');
		}
		const body = (await res.json()) as ManagementTransferOwnershipResponse;
		return mapBucket(body.bucket);
	}

	// ── Data protection (S3 XML) ─────────────────────────────────────────
	async getBucketVersioning(bucket: string): Promise<BucketVersioningStatus> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?versioning`);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load versioning status');
		}
		return parseBucketVersioning(await res.text());
	}

	async putBucketVersioning(bucket: string, status: 'Enabled' | 'Suspended'): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?versioning`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildBucketVersioningXml(status)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to update versioning status');
		}
	}

	async getBucketTagging(bucket: string): Promise<S3Tag[]> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?tagging`);
		if (res.status === 404) return [];
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket tags');
		}
		return parseTagging(await res.text());
	}

	async putBucketTagging(bucket: string, tags: S3Tag[]): Promise<void> {
		if (tags.length === 0) {
			await this.deleteBucketTagging(bucket);
			return;
		}
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?tagging`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildTaggingXml(tags)
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to save bucket tags');
		}
	}

	async deleteBucketTagging(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?tagging`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket tags');
		}
	}

	async getBucketObjectLock(bucket: string): Promise<BucketObjectLockConfig> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?object-lock`);
		if (res.status === 404) return { enabled: false };
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load Object Lock configuration');
		}
		return parseObjectLockConfig(await res.text());
	}

	async putBucketObjectLock(bucket: string, config: BucketObjectLockConfig): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?object-lock`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildObjectLockConfigXml(config)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to update Object Lock configuration');
		}
	}

	async getBucketLifecycleXml(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?lifecycle`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load lifecycle rules');
		}
		return res.text();
	}

	async putBucketLifecycleXml(bucket: string, xml: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?lifecycle`, {
			method: 'PUT',
			headers: {
				'Content-Type': 'application/xml',
				'x-amz-checksum-sha256': await sha256Base64(xml)
			},
			body: xml
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save lifecycle rules');
		}
	}

	async deleteBucketLifecycle(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?lifecycle`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete lifecycle rules');
		}
	}

	async listObjectVersions(bucket: string, prefix?: string): Promise<ObjectVersionItem[]> {
		const params = new URLSearchParams();
		if (prefix) params.set('prefix', prefix);
		const qs = params.toString();
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?versions${qs ? `&${qs}` : ''}`);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to list object versions');
		}
		return parseListObjectVersions(await res.text());
	}

	async getObjectTagging(bucket: string, key: string, versionId?: string): Promise<S3Tag[]> {
		const vq = versionId ? `&versionId=${encodeURIComponent(versionId)}` : '';
		const res = await this.s3Fetch(
			`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}?tagging${vq}`
		);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load object tags');
		}
		return parseTagging(await res.text());
	}

	async putObjectTagging(
		bucket: string,
		key: string,
		tags: S3Tag[],
		versionId?: string
	): Promise<void> {
		if (tags.length === 0) {
			await this.deleteObjectTagging(bucket, key, versionId);
			return;
		}
		const vq = versionId ? `&versionId=${encodeURIComponent(versionId)}` : '';
		const res = await this.s3Fetch(
			`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}?tagging${vq}`,
			{
				method: 'PUT',
				headers: { 'Content-Type': 'application/xml' },
				body: buildTaggingXml(tags)
			}
		);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save object tags');
		}
	}

	async deleteObjectTagging(bucket: string, key: string, versionId?: string): Promise<void> {
		const vq = versionId ? `&versionId=${encodeURIComponent(versionId)}` : '';
		const res = await this.s3Fetch(
			`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}?tagging${vq}`,
			{ method: 'DELETE' }
		);
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete object tags');
		}
	}

	async putObjectLegalHold(
		bucket: string,
		key: string,
		status: 'ON' | 'OFF',
		versionId?: string
	): Promise<void> {
		const vq = versionId ? `&versionId=${encodeURIComponent(versionId)}` : '';
		const res = await this.s3Fetch(
			`/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}?legal-hold${vq}`,
			{
				method: 'PUT',
				headers: { 'Content-Type': 'application/xml' },
				body: buildLegalHoldXml(status)
			}
		);
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to update legal hold');
		}
	}

	// ── Access control and CORS ──────────────────────────────────────────
	async getBucketPolicy(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?policy`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket policy');
		}
		return res.text();
	}

	async putBucketPolicy(bucket: string, policyJson: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?policy`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: policyJson
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to save bucket policy');
		}
	}

	async deleteBucketPolicy(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?policy`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket policy');
		}
	}

	async getPublicAccessBlock(bucket: string): Promise<PublicAccessBlockConfig> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?publicAccessBlock`);
		if (res.status === 404) {
			return {
				blockPublicAcls: false,
				ignorePublicAcls: false,
				blockPublicPolicy: false,
				restrictPublicBuckets: false
			};
		}
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load public access block');
		}
		return parsePublicAccessBlock(await res.text());
	}

	async putPublicAccessBlock(bucket: string, config: PublicAccessBlockConfig): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?publicAccessBlock`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildPublicAccessBlockXml(config)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save public access block');
		}
	}

	async getBucketOwnershipControls(bucket: string): Promise<BucketObjectOwnership> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?ownershipControls`);
		if (res.status === 404) return '';
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load ownership controls');
		}
		return parseOwnershipControls(await res.text());
	}

	async putBucketOwnershipControls(
		bucket: string,
		ownership: 'BucketOwnerEnforced' | 'BucketOwnerPreferred' | 'ObjectWriter'
	): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?ownershipControls`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildOwnershipControlsXml(ownership)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save ownership controls');
		}
	}

	async getBucketCorsXml(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?cors`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket CORS rules');
		}
		return res.text();
	}

	async putBucketCorsXml(bucket: string, xml: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?cors`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: xml
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket CORS rules');
		}
	}

	async deleteBucketCors(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?cors`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket CORS rules');
		}
	}

	// ── Encryption, notifications, website, logging, replication ─────────
	async getBucketEncryption(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?encryption`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket encryption');
		}
		return parseBucketEncryption(await res.text());
	}

	async putBucketEncryption(bucket: string, algorithm: 'AES256'): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?encryption`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildBucketEncryptionXml(algorithm)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket encryption');
		}
	}

	async deleteBucketEncryption(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?encryption`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket encryption');
		}
	}

	async getBucketNotificationXml(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?notification`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket notifications');
		}
		const text = await res.text();
		return text.includes('<TopicConfiguration') || text.includes('<QueueConfiguration')
			? text
			: null;
	}

	async putBucketNotificationXml(bucket: string, xml: string): Promise<void> {
		const body =
			xml.trim() || '<NotificationConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>';
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?notification`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket notifications');
		}
	}

	async getBucketWebsite(bucket: string): Promise<BucketWebsiteConfig | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?website`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket website configuration');
		}
		return parseBucketWebsite(await res.text());
	}

	async putBucketWebsite(bucket: string, config: BucketWebsiteConfig): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?website`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildBucketWebsiteXml(config)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket website configuration');
		}
	}

	async deleteBucketWebsite(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?website`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket website configuration');
		}
	}

	async getBucketLogging(bucket: string): Promise<BucketLoggingConfig | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?logging`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket logging configuration');
		}
		return parseBucketLogging(await res.text());
	}

	async putBucketLogging(bucket: string, config: BucketLoggingConfig | null): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?logging`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: buildBucketLoggingXml(config)
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket logging configuration');
		}
	}

	async getBucketReplicationXml(bucket: string): Promise<string | null> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?replication`);
		if (res.status === 404) return null;
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to load bucket replication configuration');
		}
		return res.text();
	}

	async putBucketReplicationXml(bucket: string, xml: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?replication`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/xml' },
			body: xml
		});
		if (!res.ok) {
			await this.throwS3Error(res, 'Failed to save bucket replication configuration');
		}
	}

	async deleteBucketReplication(bucket: string): Promise<void> {
		const res = await this.s3Fetch(`/${encodeBucketName(bucket)}?replication`, {
			method: 'DELETE'
		});
		if (!res.ok && res.status !== 204) {
			await this.throwS3Error(res, 'Failed to delete bucket replication configuration');
		}
	}
}

interface ManagementErrorResponse {
	error?: {
		message?: string;
	};
}

interface ManagementMetricsResponse {
	bucket_count: number;
	object_count: number;
	total_object_bytes: number;
	user_count: number;
	active_user_count: number;
}

interface ManagementConfigResponse {
	region: string;
	dev_mode: boolean;
	public_base_url: string;
	limits: {
		s3_max_keys: number;
		s3_delete_objects: number;
		management_object_list_limit: number;
		management_activity_limit: number;
	};
}

interface ManagementActivityItemResponse {
	id: string;
	action: ActivityAction;
	bucket: string;
	key?: string;
	size?: number;
	etag?: string;
	actor_user_id?: string;
	created_at: string;
}

interface ManagementActivityResponse {
	activity: ManagementActivityItemResponse[];
}

interface ManagementBucketResponse {
	name: string;
	owner_id: string;
	created_at: string;
	object_count: number;
	total_object_bytes: number;
}

interface ManagementBucketsResponse {
	buckets: ManagementBucketResponse[];
}

interface ManagementBucketSummaryResponse {
	bucket: ManagementBucketResponse;
}

interface ManagementObjectResponse {
	key: string;
	size: number;
	etag: string;
	content_type: string;
	created_at: string;
	updated_at: string;
	storage_provider?: string;
}

interface ManagementObjectsResponse {
	bucket: string;
	is_truncated: boolean;
	next_cursor: string;
	objects: ManagementObjectResponse[];
	common_prefixes: string[];
}

interface ManagementPublicObjectUrlResponse {
	url: string;
	expires_at: string;
	cache_control: string;
}

interface ManagementKeyResponse {
	id: string;
	display_name: string;
	access_key_id: string;
	sigv4_access_key_id: string;
	role: 'admin' | 'member';
	is_active: boolean;
	created_at: string;
	updated_at: string;
}

interface ManagementKeysResponse {
	keys: ManagementKeyResponse[];
}

interface ManagementCreateKeyResponse {
	key: ManagementKeyResponse;
	bearer_token: string;
	sigv4: {
		access_key_id: string;
		secret_key: string;
	};
}

interface ManagementUpdateKeyRequest {
	display_name?: string;
	is_active?: boolean;
}

interface ManagementUpdateKeyResponse {
	key: ManagementKeyResponse;
}

function mapConfig(config: ManagementConfigResponse): ServerConfig {
	return {
		region: config.region,
		devMode: config.dev_mode,
		publicBaseUrl: config.public_base_url,
		limits: {
			s3MaxKeys: config.limits.s3_max_keys,
			s3DeleteObjects: config.limits.s3_delete_objects,
			managementObjectListLimit: config.limits.management_object_list_limit,
			managementActivityLimit: config.limits.management_activity_limit
		}
	};
}

function mapActivity(activity: ManagementActivityItemResponse): ActivityItem {
	return {
		id: activity.id,
		action: activity.action,
		bucket: activity.bucket,
		key: activity.key,
		size: activity.size,
		etag: activity.etag,
		actorUserId: activity.actor_user_id,
		createdAt: activity.created_at
	};
}

function mapBucket(bucket: ManagementBucketResponse): Bucket {
	return {
		name: bucket.name,
		ownerId: bucket.owner_id,
		createdAt: bucket.created_at,
		objectCount: bucket.object_count,
		totalObjectBytes: bucket.total_object_bytes
	};
}

function mapObject(bucketName: string, object: ManagementObjectResponse): StorageObject {
	return {
		id: `${bucketName}/${object.key}`,
		bucketName,
		key: object.key,
		size: object.size,
		etag: object.etag,
		contentType: object.content_type,
		createdAt: object.created_at,
		updatedAt: object.updated_at,
		...(object.storage_provider === 'google_drive' ? { storageProvider: 'google_drive' } : {})
	};
}

function mapKey(key: ManagementKeyResponse): AccessKey {
	return {
		id: key.id,
		displayName: key.display_name,
		accessKeyId: key.access_key_id,
		sigV4AccessKeyId: key.sigv4_access_key_id,
		role: key.role,
		isActive: key.is_active,
		createdAt: key.created_at,
		updatedAt: key.updated_at
	};
}

function encodeObjectKeyPath(key: string): string {
	return key.split('/').map(encodeURIComponent).join('/');
}

function encodeBucketName(name: string): string {
	return encodeURIComponent(name);
}

function encodeCopySource(bucket: string, key: string): string {
	return `/${encodeBucketName(bucket)}/${encodeObjectKeyPath(key)}`;
}

function toUploadBlob(body: Blob | ArrayBuffer | string, contentType?: string): Blob | null {
	if (body instanceof Blob) {
		return body;
	}
	if (body instanceof ArrayBuffer) {
		return new Blob([body], { type: contentType });
	}
	if (typeof body === 'string') {
		return new Blob([body], { type: contentType });
	}
	return null;
}

function uploadBodySize(body: Blob | ArrayBuffer | string): number {
	if (body instanceof Blob) {
		return body.size;
	}
	if (body instanceof ArrayBuffer) {
		return body.byteLength;
	}
	return new TextEncoder().encode(body).byteLength;
}

function keyFileName(key: string): string {
	return key.split('/').filter(Boolean).pop() ?? key;
}

function partByteSize(totalBytes: number, partSize: number, partNumber: number): number {
	const start = (partNumber - 1) * partSize;
	const end = Math.min(start + partSize, totalBytes);
	return Math.max(0, end - start);
}

function reportUploadProgress(
	options: UploadObjectOptions | undefined,
	progress: UploadProgress
): void {
	options?.onProgress?.(progress);
}

function throwIfAborted(signal: AbortSignal | undefined): void {
	if (!signal?.aborted) return;
	if (signal.reason instanceof Error) {
		throw signal.reason;
	}
	throw createAbortError();
}

function createAbortError(): DOMException {
	return new DOMException('Upload cancelled', 'AbortError');
}

async function readManagementErrorMessage(res: Response): Promise<string | null> {
	const contentType = res.headers.get('content-type') ?? '';
	if (contentType.includes('application/json')) {
		try {
			const body = (await res.json()) as ManagementErrorResponse;
			return body.error?.message ?? null;
		} catch {
			return null;
		}
	}

	const text = await res.text().catch(() => '');
	return text.trim() || null;
}

interface ManagementGrantResponse {
	id: string;
	bucket: string;
	grantee_user_id: string;
	action: GrantAction;
	key_prefix: string;
	is_active: boolean;
	created_by?: string;
	note?: string;
	created_at: string;
	updated_at: string;
}

interface ManagementGrantsResponse {
	grants: ManagementGrantResponse[];
}

interface ManagementGrantEnvelopeResponse {
	grant: ManagementGrantResponse;
}

interface ManagementTransferOwnershipResponse {
	bucket: ManagementBucketResponse;
	owner_id: string;
}

function mapGrant(grant: ManagementGrantResponse): BucketGrant {
	return {
		id: grant.id,
		bucket: grant.bucket,
		granteeUserId: grant.grantee_user_id,
		action: grant.action,
		keyPrefix: grant.key_prefix,
		isActive: grant.is_active,
		createdBy: grant.created_by,
		note: grant.note,
		createdAt: grant.created_at,
		updatedAt: grant.updated_at
	};
}
