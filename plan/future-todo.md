# Future Todo: Full Self-Hosted S3 Compatibility

This document tracks the roadmap to make FBS a drop-in self-hosted S3 server for standard S3 clients and applications.

## Baseline (v0.4.0)

Measured against a local v0.4.0 server (commit `5beef36`, behind local TLS proxy for HTTPS checks):

- **ceph/s3-tests (`5b39871`, unfiltered):** 887 tests collected. AWS itself fails 235 (`fails_on_aws`). Of the 652 tests AWS passes, FBS v0.4.0 passes 209 (32%).
- **Default modern clients:**
  - `rclone` works.
  - `aws` CLI v2.44 fails uploads on HTTP and HTTPS (`aws-chunked` streaming checksums unsupported).
  - `boto3` 1.40 fails HTTPS uploads and multipart (`aws-chunked`), and default presigned URLs return 401 (SigV2).
  - AWS JS SDK v3 fails bucket creation, batch deletes (`PUT /bucket/` trailing slash rejected), and streamed uploads (`aws-chunked`).
  - `minio-go` fails bucket calls (trailing slash) and HTTP uploads (signed `aws-chunked`).
  - `restic` 0.20 fails `init` (`HEAD /bucket/` trailing slash rejected).
- **Silent wrong answers:**
  - ~70 unsupported S3 operations fall through to normal bucket or object handlers (`DELETE /bucket/key?tagging` deletes the object; `PUT /bucket/key?tagging` overwrites the file with XML; `DELETE /bucket?encryption` deletes an empty bucket; `GET /bucket?versioning`, `?object-lock`, and `?encryption` return object listings).
  - Unconfigured virtual-hosted requests route the first key segment as the bucket name.
  - `SSE-C` and `SSE-S3` headers are accepted without encrypting bytes.
  - `x-amz-acl`, `x-amz-tagging`, and `If-Match` on `DeleteObject` are ignored without error.
  - Standard HTTP metadata headers (`Content-Encoding`, `Content-Disposition`, `Content-Language`, `Expires`, per-object `Cache-Control`, `x-amz-meta-*`) and most `response-*` query overrides are dropped.
  - Delimited listing pagination can return a child key instead of the common prefix as `NextMarker`.
  - `ListBuckets` ignores `max-buckets`.
- **Unsafe recovery:** startup reconciliation deletes any backing file without a SQLite row, so restoring an older database silently deletes newer files on disk.

## Target Definition

"100% self-hosted S3 compatible" means three checkable guarantees:

1. **Zero silent fall-through.** Every one of the 108 S3 operations either works according to S3 semantics or returns the clean AWS error (`501 NotImplemented` for out-of-scope AWS-only services).
2. **Match AWS on ceph/s3-tests.** Pass the AWS-passing subset (652 tests on pinned commit `5b39871`) with a reproducible runner.
3. **Modern client matrix passes with default settings.** AWS CLI v2, boto3, AWS JS SDK v3, AWS Go SDK v2, minio-go, rclone, and restic over HTTP and HTTPS, using both path-style and virtual-hosted addressing.

### Explicit AWS-Only Exclusions

These AWS-specific cloud services return clean `501 NotImplemented` errors:

- S3 Express One Zone
- S3 Object Lambda
- S3 Select (closed to new AWS customers in 2024)
- S3 Metadata Tables, Analytics, Inventory, Metrics, Intelligent-Tiering
- Transfer Acceleration, Multi-Region Access Points, Outposts, S3 Control
- Requester Pays and BitTorrent (`?torrent`)
- AWS KMS control plane (`SSE-KMS` returns clean error unless a local KMS provider is added later)

## Architectural Decisions

- **ACLs and bucket policies:** implement both. New buckets default to `BucketOwnerEnforced` (matching AWS S3 since 2023), where ACL reads report owner `FULL_CONTROL` and non-private ACL writes return `AccessControlListNotSupported`. Buckets set to `BucketOwnerPreferred` or `ObjectWriter` accept canned and XML ACLs. Bucket policies evaluate alongside existing FBS resource grants, with explicit `Deny` taking precedence.
- **Virtual-hosted addressing:** opt-in via `--s3-domain` / `FBS_S3_DOMAIN` (accepting comma-separated base domains for wildcard DNS such as `*.fbs.jr4.in`). When unset, path-style requests continue working and ambiguous virtual-hosted requests are rejected cleanly rather than writing to the wrong bucket.
- **Signature Version 2 (SigV2):** supported alongside SigV4 for legacy clients and default boto3 presigned URLs, with a configuration toggle to disable SigV2 when SigV4-only mode is required.
- **Encryption:** SSE-S3 (`AES256`, with bucket default encryption) and SSE-C (`AES256` with customer-provided key and MD5) using authenticated 64 KiB chunked AES-256-GCM framing so random-access HTTP `Range` reads stay efficient. Raw SSE-C keys are never persisted.
- **Surfaces:** every stack layer updates all applicable surfaces (`fbs-core`, `fbs-web`, `fbs-cli`, `fbs-landing`, `docs/`, `compat/s3-tests/`) and records coverage in `docs/surface-ledger.md`.

## Stacked Work Order

### Layer 1: Roadmap and Future Todo (`s3/future-todo`)

- [x] Record full baseline, scope, architectural decisions, and stacked plan in `plan/future-todo.md`.
- [x] Align `plan/s3-compatibility.md`, `docs/README.md`, and `docs/surface-ledger.md`.

### Layer 2: Stop Wrong Answers (`s3/stop-wrong-answers`, target v0.4.1)

- [x] Strict subresource allowlist in `fbs-core/internal/s3/dispatch.go`; return `501 NotImplemented` for every unsupported bucket and object subresource.
- [x] Reject unsupported write headers (`x-amz-server-side-encryption*`, non-private `x-amz-acl`, `x-amz-tagging`, `x-amz-object-lock-*`) with clean S3 errors until later layers implement them.
- [x] Enforce `If-Match` conditional deletes on `DeleteObject`.
- [x] Prevent misrouted virtual-hosted requests from hitting the wrong bucket.
- [x] Fix delimited listing pagination (`NextMarker` / `NextContinuationToken`) in `ListObjectsV1` and `ListObjectsV2`.
- [x] Quarantine orphaned backing files on startup reconciliation instead of silently deleting them, log quarantine counts, and abort startup if orphan ratio exceeds safety threshold unless overridden.
- [x] Update docs (`s3-api.md`, `operations.md`, `storage-and-metadata.md`, `configuration.md`, `surface-ledger.md`).

### Layer 3: Modern Clients and Protocol Parity (`s3/modern-clients`, target v0.5.0)

- [ ] Streaming `aws-chunked` decoder: `STREAMING-UNSIGNED-PAYLOAD-TRAILER`, `STREAMING-AWS4-HMAC-SHA256-PAYLOAD`, `STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER`, `x-amz-decoded-content-length`, and trailing checksums (`CRC32`, `CRC32C`, `CRC64NVME`, `SHA1`, `SHA256`).
- [ ] Accept trailing slashes on all bucket routes (`/{bucket}/`).
- [ ] Virtual-hosted style routing configured via `--s3-domain` / `FBS_S3_DOMAIN` with intact `Host` signature verification.
- [ ] Persist and return full object HTTP headers (`Content-Encoding`, `Content-Disposition`, `Content-Language`, `Expires`, per-object `Cache-Control`, `x-amz-meta-*`) and all six `response-*` query overrides.
- [ ] Return stored checksums when `x-amz-checksum-mode: ENABLED`, complete `GetObjectAttributes` (checksums and parts), support `GetObject`/`HeadObject` by `?partNumber=`, and support idempotent `CompleteMultipartUpload` retry.
- [ ] `ListBuckets` pagination (`max-buckets`, `continuation-token`, `prefix`), `ListObjectsV2` `fetch-owner`, `GetBucketLocation` XML compliance, `CopyObject` self-copy validation, `416 InvalidRange` on empty/out-of-range reads.
- [ ] Presigned browser `POST /{bucket}` uploads with JSON policy validation.
- [ ] Signature Version 2 (header and query presigned) with configurable disable switch.
- [ ] Surface updates: `fbs-web` object metadata & checksum display/edit, `fbs-cli` multipart upload & metadata flags, docs and landing site updates.

### Layer 4: Data Protection (`s3/data-protection`, target v0.6.0)

- [ ] Bucket versioning (`?versioning`), version IDs, delete markers, `DeleteObject?versionId=`, `DeleteObjects` with `VersionId`, and real `ListObjectVersions` with delimiter and pagination.
- [ ] Object and bucket tagging (`?tagging`, `x-amz-tagging`, `x-amz-tagging-directive`, `x-amz-tagging-count`, AWS limits and validation).
- [ ] Full bucket lifecycle (`?lifecycle`): multiple rules, `Filter` (prefix, tag, size, `And`), `Expiration`, `NoncurrentVersionExpiration`, `NoncurrentVersionTransition`, `AbortIncompleteMultipartUpload`, preserving existing `STANDARD_IA` and `GLACIER` transitions.
- [ ] S3 Object Lock (`x-amz-bucket-object-lock-enabled`, `?object-lock`, `?retention`, `?legal-hold`, `GOVERNANCE`/`COMPLIANCE`, `x-amz-bypass-governance-retention`, automatic versioning).
- [ ] Surface updates: `fbs-web` object versions view, object tags editor, bucket settings for versioning/lifecycle/tags/lock; `fbs-cli` version and tag flags; docs and landing updates.

### Layer 5: Access Control and Per-Bucket CORS (`s3/access-and-cors`, target v0.7.0)

- [ ] Bucket policies (`?policy`, `?policyStatus`) with AWS IAM JSON parser and evaluator (`Allow`/`Deny`, `Principal`, `Action`, `Resource`, `Condition`) layered with existing FBS grants.
- [ ] Public Access Block (`?publicAccessBlock`) enforced on policy, ACL, and anonymous requests.
- [ ] Anonymous S3 access when authorized by bucket policy or ACL.
- [ ] Object Ownership Controls (`?ownershipControls`) and Bucket/Object ACLs (`?acl`, canned ACLs, XML grants).
- [ ] Per-bucket CORS API (`?cors`) with S3-aware `OPTIONS` preflight and response headers.
- [ ] Surface updates: `fbs-web` bucket policy, public access block, ownership controls, and bucket CORS settings; docs and landing updates.

### Layer 6: Encryption, Events, Website, Logging, and Replication (`s3/encryption-and-events`, target v0.8.0)

- [ ] SSE-S3 (`AES256`) with bucket default encryption (`?encryption`) and SSE-C with chunked AES-256-GCM supporting `Range` reads.
- [ ] Event notifications (`?notification`) with asynchronous webhook delivery and prefix/suffix filters.
- [ ] Static website hosting (`?website`) with index documents, error documents, redirect rules, and website host routing.
- [ ] Server access logging (`?logging`) writing S3 access log objects to target buckets.
- [ ] Bucket replication (`?replication`) with background version replication across buckets and `x-amz-replication-status`.
- [ ] Surface updates: `fbs-web` encryption, notifications, website, logging, and replication panels; `fbs-cli` SSE support; docs and landing updates.

### Layer 7: Compatibility Verification and Client Matrix (`s3/compat-verification`)

- [ ] Fix `fbs-core/compat/s3-tests/run.sh` with pinned commit SHA and optional Docker execution mode.
- [ ] Add `fbs-core/compat/client-matrix/` covering AWS CLI v2, boto3, AWS JS SDK v3, AWS Go SDK v2, minio-go, rclone, and restic over HTTP and HTTPS, path-style and virtual-hosted.
- [ ] Run full ceph/s3-tests and client matrix against the full stack and record measured results in `compat/s3-tests/results/`, `plan/s3-compatibility.md`, `plan/future-todo.md`, `docs/minio-alternatives.md`, and `docs/surface-ledger.md`.
- [ ] Add CI workflow snippet in `docs/development.md` (applying `.github/workflows/ci.yml` requires a GitHub token with `workflow` scope).
