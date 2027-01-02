// ── Bucket ──────────────────────────────────────────────────────────────────
/** Mirrors Go `metadata.Bucket` */
export interface Bucket {
	name: string;
	ownerId: string;
	createdAt: string; // ISO 8601
	objectCount?: number;
	totalObjectBytes?: number;
}

// ── Object ──────────────────────────────────────────────────────────────────
/** Mirrors Go `metadata.Object` (excludes storage_path — internal only) */
export interface StorageObject {
	id: string;
	bucketName: string;
	key: string;
	size: number;
	etag: string;
	contentType: string;
	createdAt: string;
	updatedAt: string;
	storageProvider?: 'google_drive';
}

/** Paginated object listing result, mirrors ListObjectsV2 semantics */
export interface ObjectListing {
	objects: StorageObject[];
	isTruncated: boolean;
	nextStartAfter: string | null;
	commonPrefixes: string[];
}

// ── Access Key ──────────────────────────────────────────────────────────────
/** Mirrors Go `metadata.User` (sans secret_hash — never exposed) */
export interface AccessKey {
	id: string;
	displayName: string;
	accessKeyId: string;
	sigV4AccessKeyId: string;
	role: 'admin' | 'member';
	isActive: boolean;
	createdAt: string;
	updatedAt: string;
}

/** Response when creating a new key — secret shown once */
export interface CreateKeyResponse {
	key: AccessKey;
	bearerToken: string;
	sigV4: {
		accessKeyId: string;
		secretKey: string;
	};
}

export interface CreateKeyRequest {
	displayName: string;
	role: 'admin' | 'member';
}

export interface UpdateKeyRequest {
	displayName?: string;
	isActive?: boolean;
}

// ── Dashboard ───────────────────────────────────────────────────────────────
export interface DashboardMetrics {
	totalBuckets: number;
	totalObjects: number;
	totalStorageBytes: number;
	totalKeys: number;
	activeKeys: number;
	recentUploads: StorageObject[];
}

// ── Server ──────────────────────────────────────────────────────────────────
export interface ServerConfig {
	region: string;
	devMode: boolean;
	publicBaseUrl: string;
	limits: ServerLimits;
}

export interface ServerLimits {
	s3MaxKeys: number;
	s3DeleteObjects: number;
	managementObjectListLimit: number;
	managementActivityLimit: number;
}

// ── Activity ────────────────────────────────────────────────────────────────
export type ActivityAction =
	| 'put_object'
	| 'delete_object'
	| 'delete_objects'
	| 'copy_object'
	| 'create_bucket'
	| 'delete_bucket'
	| 'force_delete_bucket'
	| 'empty_bucket'
	| 'complete_multipart_upload'
	| 'transfer_bucket_ownership'
	| 'create_grant'
	| 'update_grant'
	| 'delete_grant';

export interface ActivityItem {
	id: string;
	action: ActivityAction;
	bucket: string;
	key?: string;
	size?: number;
	etag?: string;
	actorUserId?: string;
	createdAt: string;
}

export interface ListActivityOptions {
	bucket?: string;
	action?: string;
	limit?: number;
}

// ── S3 Compatibility ────────────────────────────────────────────────────────
export interface S3Owner {
	id: string;
	displayName: string;
}

export interface S3Bucket {
	name: string;
	createdAt: string;
}

export interface S3BucketList {
	owner: S3Owner;
	buckets: S3Bucket[];
}

export interface HeadBucketResult {
	exists: boolean;
	status: number;
}

export interface BucketLocation {
	bucket: string;
	region: string;
}

export interface ListObjectsV1Options {
	prefix?: string;
	marker?: string;
	maxKeys?: number;
	delimiter?: string;
	encodingType?: 'url';
}

export interface ObjectListingV1 {
	objects: StorageObject[];
	commonPrefixes: string[];
	isTruncated: boolean;
	nextMarker: string | null;
}

export interface PublicObjectUrl {
	url: string;
	expiresAt: string;
	cacheControl: string;
}

export interface PublicObjectUrlOptions {
	expiresInSeconds?: number;
	responseContentDisposition?: string;
}

export interface ShareLink {
	code: string;
	url: string;
	bucket: string;
	key: string;
	responseContentDisposition?: string;
	createdBy: string;
	expiresAt: string | null;
	createdAt: string;
}

export interface CreateShareLinkRequest {
	bucket: string;
	key: string;
	alias?: string;
	expiresInSeconds?: number;
	responseContentDisposition?: string;
}

export interface CopyObjectRequest {
	sourceBucket: string;
	sourceKey: string;
	destinationBucket: string;
	destinationKey: string;
	metadataDirective?: 'COPY' | 'REPLACE';
	contentType?: string;
	contentEncoding?: string;
	contentDisposition?: string;
	contentLanguage?: string;
	cacheControl?: string;
	expires?: string;
	userMetadata?: Record<string, string>;
}

export interface CopyObjectResult {
	etag: string;
	lastModified: string;
}

export interface DeleteObjectsResult {
	deleted: string[];
}

// ── Upload ──────────────────────────────────────────────────────────────────
export type UploadPhase =
	| 'single'
	| 'initiating'
	| 'uploading_parts'
	| 'completing'
	| 'aborting'
	| 'done';

export interface UploadProgress {
	bucket: string;
	key: string;
	fileName: string;
	loadedBytes: number;
	totalBytes: number;
	percent: number;
	phase: UploadPhase;
	partNumber?: number;
	partCount?: number;
}

export interface UploadObjectOptions {
	signal?: AbortSignal;
	onProgress?: (progress: UploadProgress) => void;
	multipartThresholdBytes?: number;
	partSizeBytes?: number;
	concurrency?: number;
	onCompletionError?: (error: Error) => Promise<'retry' | 'abort'>;
}

export interface UploadObjectRequest {
	bucket: string;
	key: string;
	body: Blob | ArrayBuffer | string;
	contentType?: string;
	fileName?: string;
}

// ── Object Metadata ─────────────────────────────────────────────────────────
export interface ObjectChecksums {
	crc32?: string;
	crc32c?: string;
	crc64nvme?: string;
	sha1?: string;
	sha256?: string;
}

export interface ObjectMetadata {
	key: string;
	bucketName: string;
	size: number;
	etag: string;
	contentType: string;
	contentEncoding?: string;
	contentDisposition?: string;
	contentLanguage?: string;
	cacheControl?: string;
	expires?: string;
	storageClass?: string;
	versionId?: string;
	taggingCount?: number;
	objectLockMode?: 'GOVERNANCE' | 'COMPLIANCE';
	objectLockRetainUntilDate?: string;
	objectLockLegalHold?: 'ON' | 'OFF';
	serverSideEncryption?: string;
	sseCustomerAlgorithm?: string;
	sseCustomerKeyMd5?: string;
	replicationStatus?: string;
	checksums?: ObjectChecksums;
	userMetadata?: Record<string, string>;
	lastModified: string;
}

export type BucketVersioningStatus = '' | 'Enabled' | 'Suspended';

export interface S3Tag {
	key: string;
	value: string;
}

export interface BucketObjectLockConfig {
	enabled: boolean;
	defaultMode?: 'GOVERNANCE' | 'COMPLIANCE';
	defaultDays?: number;
	defaultYears?: number;
}

export interface ObjectVersionItem {
	key: string;
	versionId: string;
	isLatest: boolean;
	isDeleteMarker: boolean;
	lastModified: string;
	etag?: string;
	size?: number;
	storageClass?: string;
}

export interface PublicAccessBlockConfig {
	blockPublicAcls: boolean;
	ignorePublicAcls: boolean;
	blockPublicPolicy: boolean;
	restrictPublicBuckets: boolean;
}

export type BucketObjectOwnership =
	| ''
	| 'BucketOwnerEnforced'
	| 'BucketOwnerPreferred'
	| 'ObjectWriter';

export interface BucketWebsiteConfig {
	indexDocumentSuffix: string;
	errorDocumentKey?: string;
}

export interface BucketLoggingConfig {
	targetBucket: string;
	targetPrefix: string;
}

// ── Resource Grants (mini-IAM) ──────────────────────────────────────────────
export const GRANT_ACTIONS = [
	's3:ListBucket',
	's3:GetObject',
	's3:RestoreObject',
	's3:PutObject',
	's3:DeleteObject',
	's3:ListMultipartUploadParts',
	's3:AbortMultipartUpload'
] as const;

export type GrantAction = (typeof GRANT_ACTIONS)[number];

export interface BucketGrant {
	id: string;
	bucket: string;
	granteeUserId: string;
	action: GrantAction;
	keyPrefix: string;
	isActive: boolean;
	createdBy?: string;
	note?: string;
	createdAt: string;
	updatedAt: string;
}

export interface CreateBucketGrantRequest {
	granteeUserId?: string;
	granteeAccessKeyId?: string;
	actions: GrantAction[];
	keyPrefix: string;
	note?: string;
}

export interface UpdateBucketGrantRequest {
	keyPrefix?: string;
	isActive?: boolean;
	note?: string;
}

// ── API Client Interface ────────────────────────────────────────────────────
export interface ListObjectsOptions {
	prefix?: string;
	startAfter?: string;
	maxKeys?: number;
	delimiter?: string;
}

export interface FbsClient {
	healthCheck(): Promise<boolean>;
	// Server
	getConfig(): Promise<ServerConfig>;
	listActivity(opts?: ListActivityOptions): Promise<ActivityItem[]>;
	// Buckets
	listBuckets(): Promise<Bucket[]>;
	getBucket(name: string): Promise<Bucket>;
	createBucket(name: string): Promise<Bucket>;
	deleteBucket(name: string): Promise<void>;
	emptyBucket(name: string): Promise<void>;
	// Objects
	listObjects(bucket: string, opts?: ListObjectsOptions): Promise<ObjectListing>;
	deleteObject(bucket: string, key: string): Promise<void>;
	getObjectUrl(bucket: string, key: string): string;
	getDriveDownloadUrl(bucket: string, key: string): Promise<string>;
	createPublicObjectUrl(
		bucket: string,
		key: string,
		options?: PublicObjectUrlOptions
	): Promise<PublicObjectUrl>;
	createShareLink(req: CreateShareLinkRequest): Promise<ShareLink>;
	listShareLinks(bucket?: string): Promise<ShareLink[]>;
	deleteShareLink(code: string): Promise<void>;
	uploadObject(req: UploadObjectRequest, options?: UploadObjectOptions): Promise<void>;
	headObject(bucket: string, key: string): Promise<ObjectMetadata>;
	// Keys
	listKeys(): Promise<AccessKey[]>;
	createKey(data: CreateKeyRequest): Promise<CreateKeyResponse>;
	updateKey(id: string, data: UpdateKeyRequest): Promise<AccessKey>;
	deleteKey(id: string): Promise<void>;
	// Metrics
	getMetrics(): Promise<DashboardMetrics>;
	// S3 compatibility
	listBucketsS3(): Promise<S3BucketList>;
	headBucketS3(name: string): Promise<HeadBucketResult>;
	deleteEmptyBucketS3(name: string): Promise<void>;
	getBucketLocation(name: string): Promise<BucketLocation>;
	listObjectsV1(bucket: string, opts?: ListObjectsV1Options): Promise<ObjectListingV1>;
	copyObject(data: CopyObjectRequest): Promise<CopyObjectResult>;
	deleteObjects(bucket: string, keys: string[], quiet?: boolean): Promise<DeleteObjectsResult>;
	// Grants (mini-IAM)
	listBucketGrants(bucket: string): Promise<BucketGrant[]>;
	createBucketGrants(bucket: string, req: CreateBucketGrantRequest): Promise<BucketGrant[]>;
	updateBucketGrant(
		bucket: string,
		id: string,
		req: UpdateBucketGrantRequest
	): Promise<BucketGrant>;
	deleteBucketGrant(bucket: string, id: string): Promise<void>;
	listMyGrants(): Promise<BucketGrant[]>;
	transferBucketOwnership(bucket: string, newOwnerUserId: string): Promise<Bucket>;
	// Data protection (versioning, tagging, object lock, lifecycle)
	getBucketVersioning(bucket: string): Promise<BucketVersioningStatus>;
	putBucketVersioning(bucket: string, status: 'Enabled' | 'Suspended'): Promise<void>;
	getBucketTagging(bucket: string): Promise<S3Tag[]>;
	putBucketTagging(bucket: string, tags: S3Tag[]): Promise<void>;
	deleteBucketTagging(bucket: string): Promise<void>;
	getBucketObjectLock(bucket: string): Promise<BucketObjectLockConfig>;
	putBucketObjectLock(bucket: string, config: BucketObjectLockConfig): Promise<void>;
	getBucketLifecycleXml(bucket: string): Promise<string | null>;
	putBucketLifecycleXml(bucket: string, xml: string): Promise<void>;
	deleteBucketLifecycle(bucket: string): Promise<void>;
	listObjectVersions(bucket: string, prefix?: string): Promise<ObjectVersionItem[]>;
	getObjectTagging(bucket: string, key: string, versionId?: string): Promise<S3Tag[]>;
	putObjectTagging(bucket: string, key: string, tags: S3Tag[], versionId?: string): Promise<void>;
	deleteObjectTagging(bucket: string, key: string, versionId?: string): Promise<void>;
	putObjectLegalHold(
		bucket: string,
		key: string,
		status: 'ON' | 'OFF',
		versionId?: string
	): Promise<void>;
	// Access control and CORS
	getBucketPolicy(bucket: string): Promise<string | null>;
	putBucketPolicy(bucket: string, policyJson: string): Promise<void>;
	deleteBucketPolicy(bucket: string): Promise<void>;
	getPublicAccessBlock(bucket: string): Promise<PublicAccessBlockConfig>;
	putPublicAccessBlock(bucket: string, config: PublicAccessBlockConfig): Promise<void>;
	getBucketOwnershipControls(bucket: string): Promise<BucketObjectOwnership>;
	putBucketOwnershipControls(
		bucket: string,
		ownership: 'BucketOwnerEnforced' | 'BucketOwnerPreferred' | 'ObjectWriter'
	): Promise<void>;
	getBucketCorsXml(bucket: string): Promise<string | null>;
	putBucketCorsXml(bucket: string, xml: string): Promise<void>;
	deleteBucketCors(bucket: string): Promise<void>;
	// Encryption, notifications, website, logging, replication
	getBucketEncryption(bucket: string): Promise<string | null>;
	putBucketEncryption(bucket: string, algorithm: 'AES256'): Promise<void>;
	deleteBucketEncryption(bucket: string): Promise<void>;
	getBucketNotificationXml(bucket: string): Promise<string | null>;
	putBucketNotificationXml(bucket: string, xml: string): Promise<void>;
	getBucketWebsite(bucket: string): Promise<BucketWebsiteConfig | null>;
	putBucketWebsite(bucket: string, config: BucketWebsiteConfig): Promise<void>;
	deleteBucketWebsite(bucket: string): Promise<void>;
	getBucketLogging(bucket: string): Promise<BucketLoggingConfig | null>;
	putBucketLogging(bucket: string, config: BucketLoggingConfig | null): Promise<void>;
	getBucketReplicationXml(bucket: string): Promise<string | null>;
	putBucketReplicationXml(bucket: string, xml: string): Promise<void>;
	deleteBucketReplication(bucket: string): Promise<void>;
}
