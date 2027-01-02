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

After authentication, each data-plane operation is authorized through a fixed action catalog (`s3:ListBucket`, `s3:GetObject`, `s3:PutObject`, and related actions). Evaluation order is: **admin** → **bucket owner** → **active resource grant** (optional key prefix) → **deny**. Denied calls return S3 `AccessDenied`. Grants are managed via the Management API, not via S3 `?acl` or `?policy` (those remain unsupported). See `plan/access-control/access-control.md`.

## Supported Bucket Operations

| Operation | Request | Notes |
| --- | --- | --- |
| List buckets | `GET /` | Admins see all buckets. Members see owned buckets plus any bucket with an active grant. Supports `max-buckets`, `continuation-token`, and `prefix`. |
| Create bucket | `PUT /{bucket}` or `PUT /{bucket}/` | Empty body or `CreateBucketConfiguration` with empty or `us-east-1` location. Any authenticated user may create; becomes owner. |
| Head bucket | `HEAD /{bucket}` or `HEAD /{bucket}/` | Requires `s3:ListBucket` (or owner/admin). |
| Get bucket location | `GET /{bucket}?location` | Requires `s3:ListBucket` (or owner/admin). |
| List objects v1 | `GET /{bucket}` or `GET /{bucket}?list-type=1` | Requires `s3:ListBucket`; supports `prefix`, `delimiter`, `marker`, `max-keys`, `encoding-type=url`. |
| List objects v2 | `GET /{bucket}?list-type=2` | Requires `s3:ListBucket`; supports `prefix`, `delimiter`, `start-after`, `continuation-token`, `max-keys`, `encoding-type=url`, `fetch-owner=true`. |
| Presigned POST upload | `POST /{bucket}` (`multipart/form-data`) | Browser form uploads with SigV4 or SigV2 base64 JSON policy, `${filename}` substitution, and `200`/`201`/`204`/`303` responses. |
| List object versions | `GET /{bucket}?versions` | Compatibility stub. Returns current objects with `VersionId: "null"` and `IsLatest: true` (versioning is not supported; `delimiter` returns `501`). |
| List multipart uploads | `GET /{bucket}?uploads` | Requires `s3:ListBucket`; lists active multipart uploads (`prefix`, `key-marker`, `upload-id-marker`, `max-uploads`). |
| Get bucket lifecycle | `GET /{bucket}?lifecycle` | Owner or admin only. Returns the bucket lifecycle rule. |
| Put bucket lifecycle | `PUT /{bucket}?lifecycle` | Owner or admin only. Sets one `STANDARD_IA` or `GLACIER` transition rule. See [Lifecycle Transitions](./lifecycle-transitions.md) and [Archive Restores](./archive-restores.md). |
| Delete bucket lifecycle | `DELETE /{bucket}?lifecycle` | Owner or admin only. Removes the bucket lifecycle rule. |
| Delete bucket | `DELETE /{bucket}` | Admin or owner only; not grantable. Requires bucket to be empty. |
| Delete objects | `POST /{bucket}?delete` (also `DELETE /{bucket}?delete`) | Each key authorized for `s3:DeleteObject`; denied keys are always returned as per-key errors. Quiet mode suppresses only successful `<Deleted>` entries. AWS clients use POST. |

## Supported Object Operations

| Operation | Request | Notes |
| --- | --- | --- |
| Put object | `PUT /{bucket}/{key}` | Stores object, computes MD5 ETag, decodes `aws-chunked` streams and trailers, persists HTTP metadata headers (`Content-Type`, `Content-Encoding`, `Content-Disposition`, `Content-Language`, `Cache-Control`, `Expires`, `x-amz-meta-*`), and validates checksums when present. |
| Get object | `GET /{bucket}/{key}` | Supports `Range` (with S3 XML `416 InvalidRange`), `?partNumber=N` on multipart objects, `x-amz-checksum-mode: ENABLED`, conditional headers, and all six `response-*` query overrides. |
| Head object | `HEAD /{bucket}/{key}` | Same metadata headers as GET without body, including `partNumber`, `x-amz-checksum-mode: ENABLED`, and response overrides. |
| Get object attributes | `GET /{bucket}/{key}?attributes` | Returns requested object attributes (`ETag`, `Checksum`, `ObjectParts`, `StorageClass`, `ObjectSize`) as XML, including paginated part lists. |
| Restore object | `POST /{bucket}/{key}?restore` | Requires `s3:RestoreObject` (or owner/admin). Restores a `GLACIER` archived object. See [Archive Restores](./archive-restores.md). |
| Delete object | `DELETE /{bucket}/{key}` | Idempotent success for missing objects. Honors `If-Match` conditional deletes (`412 PreconditionFailed` on mismatch, `404 NoSuchKey` if absent). |
| Copy object | `PUT /{bucket}/{key}` with `x-amz-copy-source` | Supports copy and content-type replacement via `x-amz-metadata-directive`. |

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

Every unsupported S3 bucket or object subresource (such as `?tagging`, `?encryption`, `?versioning`, `?object-lock`, `?retention`, `?legal-hold`, `?acl`, `?cors`, `?policy`, `?website`, `?notification`, `?replication`, `?logging`, `?publicAccessBlock`, `?ownershipControls`, `?torrent`, and `?select`) returns `501 NotImplemented` across all HTTP methods instead of falling through to standard bucket or object handlers.

Unsupported write and read headers (`x-amz-server-side-encryption*`, non-private `x-amz-acl` and `x-amz-grant-*`, `x-amz-tagging`, and `x-amz-object-lock-*`) also return `501 NotImplemented` until those features are implemented. Unconfigured virtual-hosted requests (such as `*.localhost` or subdomains of `FBS_PUBLIC_BASE_URL`) return `400 InvalidRequest` instead of routing to the wrong bucket.

- ACL operations.
- Bucket CORS and policy operations through S3 routes.
- Bucket versioning (only the `ListObjectVersions` compatibility stub is provided).
- Object version IDs in copy source or object requests.
- Object Lock, object tagging, and server-side encryption.
- Operations not listed above.

