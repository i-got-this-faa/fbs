# S3 API

The S3-compatible API is rooted at `/`. Protected S3 routes accept Bearer tokens, AWS SigV4 credentials, or AWS SigV2 credentials (unless `--disable-sigv2` is set). Both path-style addressing (`/{bucket}/{key}` and `/{bucket}/`) and virtual-hosted style addressing (`{bucket}.{s3-domain}/{key}`, configured via `--s3-domain` / `FBS_S3_DOMAIN`) are supported.

SigV4 payload digests are checked against the consumed body before control
requests mutate metadata or upload streams are published. This includes a digest
in the authenticated `X-Amz-Content-SHA256` query parameter on presigned uploads
and streaming `aws-chunked` uploads (`STREAMING-UNSIGNED-PAYLOAD-TRAILER`,
`STREAMING-AWS4-HMAC-SHA256-PAYLOAD`, and `STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER`).
Header and authenticated query digests must both match when both are supplied.
`UNSIGNED-PAYLOAD` remains supported; it intentionally does not bind the body to a
digest. Object and multipart-part uploads are hashed while streaming.


## Authorization

After authentication, each data-plane operation is evaluated in order: **bucket policy explicit Deny** -> **admin / bucket owner / active FBS resource grant** -> **bucket policy Allow** (respecting Public Access Block `RestrictPublicBuckets`) -> **bucket and object ACLs** (when Object Ownership is `BucketOwnerPreferred` or `ObjectWriter`, respecting `IgnorePublicAcls`) -> **deny**. Unauthenticated requests to bucket or object paths run as an anonymous principal and succeed only when authorized by a bucket policy or ACL. Denied calls return S3 `AccessDenied`. Grants remain managed via the Management API. See `plan/access-control/access-control.md`.

## Supported Bucket Operations

| Operation | Request | Notes |
| --- | --- | --- |
| List buckets | `GET /` | Admins see all buckets. Members see owned buckets plus any bucket with an active grant. Supports `max-buckets`, `continuation-token`, and `prefix`. |
| Create bucket | `PUT /{bucket}` or `PUT /{bucket}/` | Empty body or `CreateBucketConfiguration` with empty or `us-east-1` location. Supports `x-amz-bucket-object-lock-enabled: true` (automatically enables versioning). Any authenticated user may create; becomes owner. |
| Head bucket | `HEAD /{bucket}` or `HEAD /{bucket}/` | Requires `s3:ListBucket` (or owner/admin). |
| Get bucket location | `GET /{bucket}?location` | Requires `s3:ListBucket` (or owner/admin). |
| Get / Put bucket versioning | `GET` / `PUT /{bucket}?versioning` | Owner or admin only. Supports `Enabled` and `Suspended` (suspending is blocked with `409 InvalidBucketState` when Object Lock is enabled). |
| Get / Put / Delete bucket tagging | `GET` / `PUT` / `DELETE /{bucket}?tagging` | Owner or admin only. Up to 50 tags per bucket; `GET` returns `404 NoSuchTagSet` when unset. |
| Get / Put Object Lock configuration | `GET` / `PUT /{bucket}?object-lock` | Owner or admin only. Supports enabling Object Lock on versioned buckets and `DefaultRetention` (`GOVERNANCE` or `COMPLIANCE` with `Days` or `Years`). |
| Get / Put / Delete bucket policy & status | `GET` / `PUT` / `DELETE /{bucket}?policy`, `GET /{bucket}?policyStatus` | AWS IAM JSON policies with `Allow`/`Deny`, `Principal`/`NotPrincipal`, `Action`/`NotAction`, `Resource`/`NotResource`, and `Condition` (`String*`, `Bool`, `IpAddress`, `Numeric*`, `Null`). Enforces `BlockPublicPolicy` and self-lockout confirmation (`x-amz-confirm-remove-self-bucket-access`). |
| Get / Put / Delete Public Access Block | `GET` / `PUT` / `DELETE /{bucket}?publicAccessBlock` | Enforces `BlockPublicAcls`, `IgnorePublicAcls`, `BlockPublicPolicy`, and `RestrictPublicBuckets`. |
| Get / Put / Delete Object Ownership Controls | `GET` / `PUT` / `DELETE /{bucket}?ownershipControls` | Defaults to `BucketOwnerEnforced` (configurable via `--default-object-ownership` / `FBS_DEFAULT_OBJECT_OWNERSHIP`). Supports `BucketOwnerEnforced`, `BucketOwnerPreferred`, and `ObjectWriter`. |
| Get / Put bucket ACL | `GET` / `PUT /{bucket}?acl` | Under `BucketOwnerEnforced`, `GET` reports owner `FULL_CONTROL` and writes return `400 AccessControlListNotSupported`. Under `BucketOwnerPreferred` or `ObjectWriter`, accepts canned ACLs, `x-amz-grant-*` headers, and XML `AccessControlPolicy`. |
| Get / Put / Delete bucket CORS | `GET` / `PUT` / `DELETE /{bucket}?cors` | Per-bucket CORS rules evaluated on `OPTIONS` preflight and S3 responses alongside global `FBS_CORS_ORIGINS`. |
| Get / Put / Delete bucket encryption | `GET` / `PUT` / `DELETE /{bucket}?encryption` | Configures default `AES256` (SSE-S3) encryption for new uploads. |
| Get / Put bucket notifications | `GET` / `PUT /{bucket}?notification` | Configures asynchronous S3 Event JSON webhook targets (`TopicConfiguration` / `QueueConfiguration` HTTP(S) endpoints) with prefix and suffix filters. |
| Get / Put / Delete bucket website | `GET` / `PUT` / `DELETE /{bucket}?website` | Configures static website hosting (index document, error document, `RedirectAllRequestsTo`, `RoutingRules`) served on configured `--s3-website-domain` hosts. |
| Get / Put bucket logging | `GET` / `PUT /{bucket}?logging` | Buffers and flushes S3 server access logs as objects in a target bucket under `TargetPrefix`. |
| Get / Put / Delete bucket replication | `GET` / `PUT` / `DELETE /{bucket}?replication` | Replicates newly uploaded object versions asynchronously to destination buckets on the same instance (requires versioning on source and destination). |
| List objects v1 | `GET /{bucket}` or `GET /{bucket}?list-type=1` | Requires `s3:ListBucket`; supports `prefix`, `delimiter`, `marker`, `max-keys`, `encoding-type=url`. |
| List objects v2 | `GET /{bucket}?list-type=2` | Requires `s3:ListBucket`; supports `prefix`, `delimiter`, `start-after`, `continuation-token`, `max-keys`, `encoding-type=url`, `fetch-owner=true`. |
| Presigned POST upload | `POST /{bucket}` (`multipart/form-data`) | Browser form uploads with SigV4 or SigV2 base64 JSON policy, `${filename}` substitution, tagging, Object Lock, and `200`/`201`/`204`/`303` responses. |
| List object versions | `GET /{bucket}?versions` | Lists object versions and delete markers with `prefix`, `delimiter`, `key-marker`, `version-id-marker`, `max-keys`, and `encoding-type=url`. |
| List multipart uploads | `GET /{bucket}?uploads` | Requires `s3:ListBucket`; lists active multipart uploads (`prefix`, `key-marker`, `upload-id-marker`, `max-uploads`). |
| Get bucket lifecycle | `GET /{bucket}?lifecycle` | Owner or admin only. Returns the bucket lifecycle XML configuration. |
| Put bucket lifecycle | `PUT /{bucket}?lifecycle` | Owner or admin only. Supports multiple rules, `Filter`/`And` (prefix, tags, object size), `Transition` (`STANDARD_IA`/`GLACIER`), `Expiration` (`Days`, `Date`, `ExpiredObjectDeleteMarker`), `NoncurrentVersionExpiration`, `NoncurrentVersionTransition`, and `AbortIncompleteMultipartUpload`. See [Lifecycle Transitions](./lifecycle-transitions.md) and [Archive Restores](./archive-restores.md). |
| Delete bucket lifecycle | `DELETE /{bucket}?lifecycle` | Owner or admin only. Removes the bucket lifecycle configuration. |
| Delete bucket | `DELETE /{bucket}` | Admin or owner only; not grantable. Requires bucket to have no live objects, noncurrent versions, or delete markers. |
| Delete objects | `POST /{bucket}?delete` (also `DELETE /{bucket}?delete`) | Supports `<VersionId>`, `<ETag>`, and `x-amz-bypass-governance-retention`. Each key authorized for `s3:DeleteObject`; locked or denied keys return per-key errors. |

## Supported Object Operations

| Operation | Request | Notes |
| --- | --- | --- |
| Put object | `PUT /{bucket}/{key}` | Stores object (creating a new version when bucket versioning is enabled), computes MD5 ETag, decodes `aws-chunked` streams and trailers, persists HTTP metadata headers, `x-amz-tagging`, and Object Lock headers (or bucket default retention), applies SSE-S3 (`AES256`) or SSE-C (`x-amz-server-side-encryption-customer-*`) chunked AES-256-GCM encryption, emits notifications, triggers replication, and validates checksums when present. |
| Get object | `GET /{bucket}/{key}` | Supports `?versionId=`, `Range` (including random-access decryption for SSE-S3 and SSE-C, with S3 XML `416 InvalidRange`), `?partNumber=N`, `x-amz-checksum-mode: ENABLED`, conditional headers, and all six `response-*` query overrides. Emits `x-amz-version-id`, `x-amz-tagging-count`, Object Lock, SSE, and `x-amz-replication-status` headers when set. |
| Head object | `HEAD /{bucket}/{key}` | Same metadata headers as GET without body, including `?versionId=`, `partNumber`, SSE-C key verification, `x-amz-checksum-mode: ENABLED`, and response overrides. |
| Get / Put / Delete object tagging | `GET` / `PUT` / `DELETE /{bucket}/{key}?tagging[&versionId=]` | Up to 10 tags per object version. `GET` returns `<Tagging><TagSet/></Tagging>` when empty. |
| Get / Put object retention | `GET` / `PUT /{bucket}/{key}?retention[&versionId=]` | Enforces `GOVERNANCE` (bypassable with `x-amz-bypass-governance-retention: true`) and `COMPLIANCE` (cannot be shortened or downgraded). |
| Get / Put object legal hold | `GET` / `PUT /{bucket}/{key}?legal-hold[&versionId=]` | Sets `ON` or `OFF`. Objects with `ON` cannot be permanently deleted. |
| Get / Put object ACL | `GET` / `PUT /{bucket}/{key}?acl[&versionId=]` | Respects bucket Object Ownership Controls and `BlockPublicAcls`. Supports canned ACLs, `x-amz-grant-*` headers, and XML `AccessControlPolicy`. |
| Get object attributes | `GET /{bucket}/{key}?attributes` | Returns requested object attributes (`ETag`, `Checksum`, `ObjectParts`, `StorageClass`, `ObjectSize`) as XML, including paginated part lists. |
| Restore object | `POST /{bucket}/{key}?restore` | Requires `s3:RestoreObject` (or owner/admin). Restores a `GLACIER` archived object. See [Archive Restores](./archive-restores.md). |
| Delete object | `DELETE /{bucket}/{key}[?versionId=]` | Creates a delete marker on versioned buckets when `versionId` is omitted, or permanently removes a specific version (promoting the previous version if latest). Enforces Object Lock and `If-Match`. |
| Copy object | `PUT /{bucket}/{key}` with `x-amz-copy-source` | Supports `?versionId=` in copy source, `x-amz-metadata-directive`, `x-amz-tagging-directive`, and Object Lock headers. |

PutObject, CopyObject, and CreateMultipartUpload accept `x-amz-storage-class`
values `STANDARD` and `STANDARD_IA`. If omitted, the destination bucket default
applies. New buckets default to `STANDARD`; use the signed
`x-fbs-default-storage-class` header on CreateBucket to choose another default.
Existing objects and buckets are migrated as `STANDARD`. Other values return
HTTP 400 `InvalidStorageClass`. GET and HEAD report `x-amz-storage-class` only
on non-Standard objects, while listings include the class for every object.

Configured NAS mappings select a physical target for new writes. Multipart
uploads retain the class and target selected at initiation until completion or
abort, even if the mapping changes.

Object reads return:

- `ETag`
- `Content-Length`
- `Last-Modified`
- `Content-Type`
- configured `Cache-Control`
- optional `Content-Disposition` selected with `response-content-disposition`.

Object GET and HEAD responses include `X-Content-Type-Options: nosniff`. FBS preserves the stored `Content-Type`, including for binary objects. To force a download, add the optional query parameter:

```http
GET /{bucket}/archive.tar.gz?response-content-disposition=attachment%3B%20filename%3D%22archive.tar.gz%22
```

Omitting `response-content-disposition` leaves normal S3 object-read behavior unchanged. SigV4 clients must include this parameter in the signed query string.

Browser scripts from configured CORS origins can read `Content-Disposition`. See [CORS configuration](./configuration.md#cors).

## Multipart Uploads

| Operation | Request | Notes |
| --- | --- | --- |
| Create multipart upload | `POST /{bucket}/{key}?uploads` | Returns upload ID. |
| Upload part | `PUT /{bucket}/{key}?partNumber={n}&uploadId={id}` | Part number must be 1 through 10000. |
| Upload part copy | `PUT /{bucket}/{key}?partNumber={n}&uploadId={id}` with `x-amz-copy-source` | Copies bytes from an existing object into a multipart part. |
| List parts | `GET /{bucket}/{key}?uploadId={id}` | Requires `s3:ListMultipartUploadParts` (or owner/admin). Lists uploaded parts for an active upload. |
| Complete multipart upload | `POST /{bucket}/{key}?uploadId={id}` | Requires XML part list in ascending order. |
| Abort multipart upload | `DELETE /{bucket}/{key}?uploadId={id}` | Deletes metadata and uploaded part files. |

Completion validates:

- All requested part numbers exist.
- Requested ETags match stored part ETags.
- Parts are strictly ascending with no duplicates.
- Every part except the last is at least 5 MiB by default.

Multipart ETags use the standard MD5-of-part-MD5s format with a `-{part_count}` suffix.

Completion supports `If-Match` and `If-None-Match` against the current object. A failed condition returns `412 PreconditionFailed`, or `404 NoSuchKey` when `If-Match` names a missing key. The upload remains active with its parts intact, and the existing object is unchanged. Clients can abort the upload or retry completion once the condition is satisfied. Each retry checks the current object again; failed assembly files are discarded.

## Destination Write Conditions

PUT and CopyObject accept destination `If-Match` and `If-None-Match` conditions.
The condition check and replacement occur in the same SQLite write transaction.
A rejected condition returns `412 PreconditionFailed`; `If-Match` on a missing
object returns `404 NoSuchKey`. A failed write discards its new backing file and
preserves the existing object. The path returned by the transaction identifies
the version actually replaced, so concurrent writes clean up the correct file.

Delimited listings count Unicode characters consistently with SQLite and include
the entire delimiter when forming a common prefix.

## Checksums

Put object and upload part compute MD5 while streaming. The computed MD5 hex string is stored as the object or part ETag.

The server validates these request headers when present:

- `Content-MD5`
- `X-Amz-Content-SHA256`, except `UNSIGNED-PAYLOAD`
- `x-amz-checksum-sha1`
- `x-amz-checksum-sha256`
- `x-amz-checksum-crc32`
- `x-amz-checksum-crc32c`
- `x-amz-checksum-crc64nvme`

Invalid digest encoding returns an S3 digest error. Checksum mismatch rejects the upload before metadata commit and deletes the new backing file.

Multi-object delete requires a signed digest:

- `Content-MD5`, or
- `X-Amz-Content-SHA256` with a real SHA-256 payload hash.

Unsigned delete digests are rejected.

## Bucket Name Rules

Bucket names must:

- Be 3 to 63 characters.
- Be lowercase.
- Use only lowercase letters, digits, `-`, and `.`.
- Start and end with a letter or digit.
- Not look like an IP address.
- Not contain `..`, `.-`, or `-.`.
- Not be `public`, which is reserved for signed public read URLs.

Share links are served from `/s/{code}`. That path cannot collide with a bucket, because `s` is shorter than the 3-character minimum, so share links need no reserved bucket name.

## Object Key Rules

Object keys must:

- Be non-empty.
- Be at most 1024 bytes.
- Be valid UTF-8.
- Not start with `/`.
- Not equal `.` or `..`.
- Not contain null bytes, newlines, carriage returns, or path traversal segments.

Keys may contain `/`. The final object backing filename is still an opaque UUID path; the key is stored in metadata.

## Listing

`max-keys` defaults to 1000 and is capped at 1000.

ListObjectsV2 continuation tokens are base64 URL encoding of the last returned cursor key. Tokens longer than 1500 characters, or decoded keys longer than 1024 bytes, are rejected.

When `delimiter` is present, keys are grouped into common prefixes at the first delimiter after the requested prefix.

`encoding-type=url` URL-encodes keys, prefixes, delimiters, markers, and start-after values in list responses.

## Unsupported S3 Features

Every unsupported S3 bucket or object subresource (such as `?accelerate`, `?analytics`, `?inventory`, `?metrics`, `?intelligent-tiering`, `?requestPayment`, `?torrent`, and `?select`) returns `501 NotImplemented` across all HTTP methods instead of falling through to standard bucket or object handlers.

AWS KMS headers (`x-amz-server-side-encryption: aws:kms` / `aws:kms:dsse`, `x-amz-server-side-encryption-aws-kms-key-id`, `x-amz-server-side-encryption-context`, `x-amz-server-side-encryption-bucket-key-enabled`) return `501 NotImplemented`. Unconfigured virtual-hosted requests (such as `*.localhost` or subdomains of `FBS_PUBLIC_BASE_URL`) return `400 InvalidRequest` instead of routing to the wrong bucket.

- AWS KMS server-side encryption (`SSE-KMS` / `DSSE-KMS`).
- AWS-only cloud services (S3 Express One Zone, Object Lambda, S3 Select, Metadata Tables, Analytics, Inventory, Metrics, Intelligent-Tiering, Transfer Acceleration, Requester Pays, BitTorrent).
- Operations not listed above.

