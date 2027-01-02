import type {
	BucketLocation,
	BucketLoggingConfig,
	BucketObjectLockConfig,
	BucketObjectOwnership,
	BucketVersioningStatus,
	BucketWebsiteConfig,
	CopyObjectResult,
	DeleteObjectsResult,
	ObjectListing,
	ObjectListingV1,
	ObjectVersionItem,
	PublicAccessBlockConfig,
	S3BucketList,
	S3Tag,
	StorageObject
} from '$lib/types/api';

/**
 * Parse an S3 XML error response and extract the human-readable message.
 * Returns null if parsing fails (non-XML error body).
 */
export function parseS3ErrorMessage(xml: string): string | null {
	const msgMatch = xml.match(/<Message>(.*?)<\/Message>/);
	const codeMatch = xml.match(/<Code>(.*?)<\/Code>/);
	if (msgMatch) {
		return codeMatch ? `${codeMatch[1]}: ${msgMatch[1]}` : msgMatch[1];
	}
	return null;
}

export function parseListBuckets(xml: string): S3BucketList {
	const doc = parseXml(xml);
	const buckets = Array.from(doc.querySelectorAll('Bucket')).map((bucket) => ({
		name: getTextContent(bucket, 'Name') ?? '',
		createdAt: getTextContent(bucket, 'CreationDate') ?? ''
	}));

	return {
		owner: {
			id: getTextContent(doc, 'Owner > ID') ?? getTextContent(doc, 'ID') ?? '',
			displayName:
				getTextContent(doc, 'Owner > DisplayName') ?? getTextContent(doc, 'DisplayName') ?? ''
		},
		buckets
	};
}

export function parseBucketLocation(xml: string, bucket: string): BucketLocation {
	const doc = parseXml(xml);
	const region = getTextContent(doc, 'LocationConstraint') || 'us-east-1';
	return { bucket, region };
}

/**
 * Parse an S3 ListObjectsV2 XML response into our ObjectListing shape.
 */
export function parseListObjectsV2(xml: string): ObjectListing {
	const doc = parseXml(xml);

	const objects: StorageObject[] = [];
	const commonPrefixes: string[] = [];

	const bucketName = getTextContent(doc, 'Name') ?? '';

	// Parse <Contents> elements
	for (const el of doc.querySelectorAll('Contents')) {
		const key = getTextContent(el, 'Key') ?? '';
		const lastModified = getTextContent(el, 'LastModified') ?? '';
		const etag = getTextContent(el, 'ETag') ?? '';
		const size = parseInt(getTextContent(el, 'Size') ?? '0', 10);

		objects.push({
			id: `${bucketName}/${key}`,
			bucketName,
			key,
			size,
			etag: etag.replace(/&quot;|"/g, ''),
			contentType: guessContentType(key),
			createdAt: lastModified,
			updatedAt: lastModified
		});
	}

	// Parse <CommonPrefixes> elements
	for (const el of doc.querySelectorAll('CommonPrefixes')) {
		const prefix = getTextContent(el, 'Prefix');
		if (prefix) commonPrefixes.push(prefix);
	}

	const isTruncated = getTextContent(doc, 'IsTruncated') === 'true';
	const nextToken = getTextContent(doc, 'NextContinuationToken');

	return {
		objects,
		isTruncated,
		nextStartAfter: nextToken ?? null,
		commonPrefixes
	};
}

export function parseListObjectsV1(xml: string): ObjectListingV1 {
	const doc = parseXml(xml);
	const objects = parseContents(doc);
	const commonPrefixes = parseCommonPrefixes(doc);
	const isTruncated = getTextContent(doc, 'IsTruncated') === 'true';
	const nextMarker =
		getTextContent(doc, 'NextMarker') ??
		(isTruncated ? (objects[objects.length - 1]?.key ?? null) : null);

	return {
		objects,
		commonPrefixes,
		isTruncated,
		nextMarker
	};
}

export function parseCopyObjectResult(xml: string): CopyObjectResult {
	const doc = parseXml(xml);
	return {
		etag: normalizeEtag(getTextContent(doc, 'ETag') ?? ''),
		lastModified: getTextContent(doc, 'LastModified') ?? ''
	};
}

export function parseDeleteObjectsResult(xml: string): DeleteObjectsResult {
	const doc = parseXml(xml);
	const deleted = Array.from(doc.querySelectorAll('Deleted'))
		.map((node) => getTextContent(node, 'Key'))
		.filter((key): key is string => key !== null);

	return { deleted };
}

export function parseInitiateMultipartUploadResult(xml: string): {
	bucket: string;
	key: string;
	uploadId: string;
} {
	const doc = parseXml(xml);
	const uploadId = getTextContent(doc, 'UploadId');
	if (!uploadId) {
		throw new Error('Multipart upload response did not include an UploadId');
	}

	return {
		bucket: getTextContent(doc, 'Bucket') ?? '',
		key: getTextContent(doc, 'Key') ?? '',
		uploadId
	};
}

export function buildDeleteObjectsXml(keys: string[], quiet = false): string {
	const objects = keys.map((key) => `<Object><Key>${escapeXml(key)}</Key></Object>`).join('');
	return `<Delete><Quiet>${quiet ? 'true' : 'false'}</Quiet>${objects}</Delete>`;
}

export function buildCompleteMultipartUploadXml(
	parts: Array<{ partNumber: number; etag: string }>
): string {
	const partXml = parts
		.map(
			(part) =>
				`<Part><PartNumber>${part.partNumber}</PartNumber><ETag>${escapeXml(part.etag)}</ETag></Part>`
		)
		.join('');
	return `<CompleteMultipartUpload>${partXml}</CompleteMultipartUpload>`;
}

export function parseBucketVersioning(xml: string): BucketVersioningStatus {
	const doc = parseXml(xml);
	const status = getTextContent(doc, 'Status')?.trim() ?? '';
	if (status === 'Enabled' || status === 'Suspended') return status;
	return '';
}

export function buildBucketVersioningXml(status: 'Enabled' | 'Suspended'): string {
	return `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>${status}</Status></VersioningConfiguration>`;
}

export function parseTagging(xml: string): S3Tag[] {
	const doc = parseXml(xml);
	return Array.from(doc.querySelectorAll('Tag')).map((node) => ({
		key: getTextContent(node, 'Key') ?? '',
		value: getTextContent(node, 'Value') ?? ''
	}));
}

export function buildTaggingXml(tags: S3Tag[]): string {
	const body = tags
		.map((t) => `<Tag><Key>${escapeXml(t.key)}</Key><Value>${escapeXml(t.value)}</Value></Tag>`)
		.join('');
	return `<Tagging xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><TagSet>${body}</TagSet></Tagging>`;
}

export function parseObjectLockConfig(xml: string): BucketObjectLockConfig {
	const doc = parseXml(xml);
	const enabled = getTextContent(doc, 'ObjectLockEnabled') === 'Enabled';
	const modeRaw = getTextContent(doc, 'DefaultRetention > Mode');
	const daysRaw = getTextContent(doc, 'DefaultRetention > Days');
	const yearsRaw = getTextContent(doc, 'DefaultRetention > Years');
	const defaultMode = modeRaw === 'GOVERNANCE' || modeRaw === 'COMPLIANCE' ? modeRaw : undefined;
	return {
		enabled,
		defaultMode,
		defaultDays: daysRaw ? Number(daysRaw) : undefined,
		defaultYears: yearsRaw ? Number(yearsRaw) : undefined
	};
}

export function buildObjectLockConfigXml(config: BucketObjectLockConfig): string {
	let ruleXml = '';
	if (config.defaultMode && (config.defaultDays || config.defaultYears)) {
		const periodXml = config.defaultDays
			? `<Days>${config.defaultDays}</Days>`
			: `<Years>${config.defaultYears}</Years>`;
		ruleXml = `<Rule><DefaultRetention><Mode>${config.defaultMode}</Mode>${periodXml}</DefaultRetention></Rule>`;
	}
	return `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled>${ruleXml}</ObjectLockConfiguration>`;
}

export function parseListObjectVersions(xml: string): ObjectVersionItem[] {
	const doc = parseXml(xml);
	const items: ObjectVersionItem[] = [];
	for (const el of doc.querySelectorAll('Version')) {
		items.push({
			key: getTextContent(el, 'Key') ?? '',
			versionId: getTextContent(el, 'VersionId') ?? 'null',
			isLatest: getTextContent(el, 'IsLatest') === 'true',
			isDeleteMarker: false,
			lastModified: getTextContent(el, 'LastModified') ?? '',
			etag: normalizeEtag(getTextContent(el, 'ETag') ?? ''),
			size: parseInt(getTextContent(el, 'Size') ?? '0', 10),
			storageClass: getTextContent(el, 'StorageClass') ?? 'STANDARD'
		});
	}
	for (const el of doc.querySelectorAll('DeleteMarker')) {
		items.push({
			key: getTextContent(el, 'Key') ?? '',
			versionId: getTextContent(el, 'VersionId') ?? 'null',
			isLatest: getTextContent(el, 'IsLatest') === 'true',
			isDeleteMarker: true,
			lastModified: getTextContent(el, 'LastModified') ?? ''
		});
	}
	return items;
}

export function buildLegalHoldXml(status: 'ON' | 'OFF'): string {
	return `<LegalHold xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>${status}</Status></LegalHold>`;
}

export function parsePublicAccessBlock(xml: string): PublicAccessBlockConfig {
	const doc = parseXml(xml);
	return {
		blockPublicAcls: getTextContent(doc, 'BlockPublicAcls') === 'true',
		ignorePublicAcls: getTextContent(doc, 'IgnorePublicAcls') === 'true',
		blockPublicPolicy: getTextContent(doc, 'BlockPublicPolicy') === 'true',
		restrictPublicBuckets: getTextContent(doc, 'RestrictPublicBuckets') === 'true'
	};
}

export function buildPublicAccessBlockXml(config: PublicAccessBlockConfig): string {
	return `<PublicAccessBlockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><BlockPublicAcls>${config.blockPublicAcls}</BlockPublicAcls><IgnorePublicAcls>${config.ignorePublicAcls}</IgnorePublicAcls><BlockPublicPolicy>${config.blockPublicPolicy}</BlockPublicPolicy><RestrictPublicBuckets>${config.restrictPublicBuckets}</RestrictPublicBuckets></PublicAccessBlockConfiguration>`;
}

export function parseOwnershipControls(xml: string): BucketObjectOwnership {
	const doc = parseXml(xml);
	const val = getTextContent(doc, 'ObjectOwnership')?.trim() ?? '';
	if (val === 'BucketOwnerEnforced' || val === 'BucketOwnerPreferred' || val === 'ObjectWriter') {
		return val;
	}
	return '';
}

export function buildOwnershipControlsXml(
	ownership: 'BucketOwnerEnforced' | 'BucketOwnerPreferred' | 'ObjectWriter'
): string {
	return `<OwnershipControls xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ObjectOwnership>${ownership}</ObjectOwnership></Rule></OwnershipControls>`;
}

export function parseBucketEncryption(xml: string): string | null {
	const doc = parseXml(xml);
	const alg = getTextContent(doc, 'SSEAlgorithm')?.trim();
	return alg || null;
}

export function buildBucketEncryptionXml(algorithm: 'AES256'): string {
	return `<ServerSideEncryptionConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>${algorithm}</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`;
}

export function parseBucketWebsite(xml: string): BucketWebsiteConfig | null {
	const doc = parseXml(xml);
	const suffix = getTextContent(doc, 'IndexDocument > Suffix')?.trim();
	if (!suffix) return null;
	const errorKey = getTextContent(doc, 'ErrorDocument > Key')?.trim() || undefined;
	return { indexDocumentSuffix: suffix, errorDocumentKey: errorKey };
}

export function buildBucketWebsiteXml(config: BucketWebsiteConfig): string {
	const errXml = config.errorDocumentKey
		? `<ErrorDocument><Key>${escapeXml(config.errorDocumentKey)}</Key></ErrorDocument>`
		: '';
	return `<WebsiteConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IndexDocument><Suffix>${escapeXml(config.indexDocumentSuffix)}</Suffix></IndexDocument>${errXml}</WebsiteConfiguration>`;
}

export function parseBucketLogging(xml: string): BucketLoggingConfig | null {
	const doc = parseXml(xml);
	const targetBucket = getTextContent(doc, 'LoggingEnabled > TargetBucket')?.trim();
	if (!targetBucket) return null;
	const targetPrefix = getTextContent(doc, 'LoggingEnabled > TargetPrefix') ?? '';
	return { targetBucket, targetPrefix };
}

export function buildBucketLoggingXml(config: BucketLoggingConfig | null): string {
	if (!config || !config.targetBucket.trim()) {
		return `<BucketLoggingStatus xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>`;
	}
	return `<BucketLoggingStatus xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><LoggingEnabled><TargetBucket>${escapeXml(config.targetBucket.trim())}</TargetBucket><TargetPrefix>${escapeXml(config.targetPrefix)}</TargetPrefix></LoggingEnabled></BucketLoggingStatus>`;
}

function parseXml(xml: string): Document {
	const parser = new DOMParser();
	const doc = parser.parseFromString(xml, 'application/xml');
	const parserError = doc.querySelector('parsererror');
	if (parserError) {
		throw new Error(parserError.textContent ?? 'Invalid XML response');
	}
	return doc;
}

function getTextContent(parent: Document | Element, tagName: string): string | null {
	const el = parent.querySelector(tagName);
	return el?.textContent ?? null;
}

function parseContents(doc: Document): StorageObject[] {
	const bucketName = getTextContent(doc, 'Name') ?? '';

	return Array.from(doc.querySelectorAll('Contents')).map((el) => {
		const key = getTextContent(el, 'Key') ?? '';
		const lastModified = getTextContent(el, 'LastModified') ?? '';
		const etag = getTextContent(el, 'ETag') ?? '';
		const size = parseInt(getTextContent(el, 'Size') ?? '0', 10);

		return {
			id: `${bucketName}/${key}`,
			bucketName,
			key,
			size,
			etag: normalizeEtag(etag),
			contentType: guessContentType(key),
			createdAt: lastModified,
			updatedAt: lastModified
		};
	});
}

function parseCommonPrefixes(doc: Document): string[] {
	return Array.from(doc.querySelectorAll('CommonPrefixes'))
		.map((el) => getTextContent(el, 'Prefix'))
		.filter((prefix): prefix is string => prefix !== null);
}

function normalizeEtag(etag: string): string {
	return etag.replace(/&quot;|"/g, '');
}

function escapeXml(value: string): string {
	return value
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;')
		.replace(/"/g, '&quot;')
		.replace(/'/g, '&apos;');
}

/** Best-effort content type guess from file extension (S3 ListObjectsV2 doesn't include it) */
function guessContentType(key: string): string {
	const ext = key.split('.').pop()?.toLowerCase() ?? '';
	const map: Record<string, string> = {
		jpg: 'image/jpeg',
		jpeg: 'image/jpeg',
		png: 'image/png',
		gif: 'image/gif',
		webp: 'image/webp',
		svg: 'image/svg+xml',
		mp4: 'video/mp4',
		webm: 'video/webm',
		mp3: 'audio/mpeg',
		wav: 'audio/wav',
		pdf: 'application/pdf',
		json: 'application/json',
		xml: 'application/xml',
		html: 'text/html',
		css: 'text/css',
		js: 'application/javascript',
		ts: 'application/typescript',
		txt: 'text/plain',
		md: 'text/markdown',
		csv: 'text/csv',
		zip: 'application/zip',
		gz: 'application/gzip',
		tar: 'application/x-tar',
		toml: 'application/toml',
		yaml: 'application/yaml',
		yml: 'application/yaml',
		sql: 'application/sql',
		log: 'text/plain'
	};
	return map[ext] ?? 'application/octet-stream';
}
