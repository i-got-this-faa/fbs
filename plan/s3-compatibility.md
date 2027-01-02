# S3 Compatibility: fbs-core vs AWS S3

## Overview

`fbs-core` is a single-node, self-hosted S3-compatible storage server backed by
local disk (plus optional NAS and Glacier tiers) and embedded SQLite. The
roadmap and per-layer breakdown live in [`plan/future-todo.md`](./future-todo.md).

**Related docs**

| Doc | Role |
| --- | --- |
| [`plan/future-todo.md`](./future-todo.md) | Stacked roadmap and measured compatibility results |
| [`plan/access-control/access-control.md`](./access-control/access-control.md) | Resource grants architecture |
| [`compat/s3-tests/markers.md`](../fbs-core/compat/s3-tests/markers.md) | Why `ceph/s3-tests` markers are dropped or kept |
| [`compat/client-matrix/README.md`](../fbs-core/compat/client-matrix/README.md) | Multi-client S3 verification matrix |
| [`docs/s3-api.md`](../docs/s3-api.md) | Implemented S3 protocol reference |

Status labels used below:

| Status | Meaning |
| --- | --- |
| **Implemented** | Shipped in `fbs-core` and tested in `go test` and compatibility suites |
| **Out of scope** | AWS-only cloud service returning `501 NotImplemented` |

## Core Data Plane and Protocol Surface

| Feature | Status | Notes |
| --- | --- | --- |
| ListBuckets (`max-buckets`, `continuation-token`, `prefix`) | Implemented | Admin sees all; members see owned plus granted buckets |
| CreateBucket / HeadBucket / DeleteBucket / GetBucketLocation | Implemented | Trailing slash routes (`/{bucket}/`), Object Lock header, Ownership header |
| ListObjects v1 / v2 (`delimiter`, `encoding-type=url`, `fetch-owner`) | Implemented | 77/85 (91%) passing in `ceph/s3-tests` |
| PutObject / GetObject / HeadObject / DeleteObject / DeleteObjects | Implemented | Full HTTP metadata headers, six `response-*` overrides, `If-Match` conditional deletes |
| CopyObject (`COPY`/`REPLACE` metadata and tags, versioned source) | Implemented | 13/13 (100%) passing in `ceph/s3-tests` |
| Multipart upload (`Create`, `UploadPart`, `UploadPartCopy`, `ListParts`, `Complete`, `Abort`, `?partNumber=`) | Implemented | Idempotent complete retry, composite checksums, `GetObjectAttributes` `PartsCount` |
| Streaming `aws-chunked` and flexible checksums (`CRC32`, `CRC32C`, `CRC64NVME`, `SHA1`, `SHA256`) | Implemented | Unsigned and signed chunked bodies with trailers; full-object checksums omitted on `Range` GET |
| Presigned browser `POST /{bucket}` | Implemented | SigV4 and SigV2 policies, `${filename}`, size/condition checks (27/31 passing) |
| Addressing (`path-style` and `virtual-hosted`) | Implemented | Opt-in via `--s3-domain` / `FBS_S3_DOMAIN`; unconfigured subdomains return `400 InvalidRequest` |
| Auth protocols (Bearer, SigV4, SigV2, Anonymous) | Implemented | SigV2 toggleable via `--disable-sigv2`; anonymous allowed only via policy or ACL |

## Access Control and CORS

| Feature | Status | Notes |
| --- | --- | --- |
| Admin / member roles + bucket ownership | Implemented | Owner short-circuit on owned buckets |
| Mini-IAM resource grants (Management API) | Implemented | Fixed actions + optional key prefix |
| Bucket policies (`?policy`, `?policyStatus`) | Implemented | IAM JSON evaluator layered with grants; explicit `Deny` takes precedence |
| Public Access Block (`?publicAccessBlock`) | Implemented | Enforces `BlockPublicAcls`, `IgnorePublicAcls`, `BlockPublicPolicy`, `RestrictPublicBuckets` |
| Object Ownership Controls (`?ownershipControls`) and ACLs (`?acl`) | Implemented | Defaults to `BucketOwnerEnforced`; optional ACLs under `BucketOwnerPreferred` / `ObjectWriter` |
| Per-bucket CORS (`?cors`) | Implemented | Evaluated alongside global `FBS_CORS_ALLOWED_ORIGINS` |
| AWS IAM users / groups / roles / STS / OIDC / cross-account | Out of scope | Local `users` table and long-lived keys |

## Data Protection, Encryption, and Bucket Services

| Feature | Status | Notes |
| --- | --- | --- |
| Versioning (`?versioning`, `?versions`, delete markers) | Implemented | 29/37 (78%) passing in `ceph/s3-tests` |
| Object and bucket tagging (`?tagging`, `x-amz-tagging`) | Implemented | 7/9 (78%) passing in `ceph/s3-tests` |
| Lifecycle policies (`?lifecycle`) | Implemented | Multi-rule transitions, expiration, noncurrent rules, multipart abort, tag/size filters (13/19 passing) |
| S3 Object Lock (WORM retention and legal hold) | Implemented | `GOVERNANCE` (with bypass), `COMPLIANCE`, legal hold (45/46 = 98% passing) |
| Encryption (SSE-S3 `AES256`, SSE-C) | Implemented | 64 KiB chunked AES-256-GCM supporting `Range` reads; raw SSE-C keys never persisted |
| Encryption (SSE-KMS / DSSE-KMS) | Out of scope | Returns `501 NotImplemented` |
| Event notifications (`?notification`) | Implemented | Asynchronous HTTP(S) webhook delivery with prefix/suffix filters |
| Static website hosting (`?website`, `--s3-website-domain`) | Implemented | Index/error docs, `RedirectAllRequestsTo`, `RoutingRules` |
| Server access logging (`?logging`) | Implemented | Buffers and flushes access log objects to target bucket |
| Cross-bucket replication (`?replication`) | Implemented | Asynchronous version replication across versioned buckets on the same instance |
| S3 Select, AppendObject, Inventory, Analytics, Metrics, Metadata Tables, Transfer Acceleration, Requester Pays, BitTorrent, S3 Control | Out of scope | Returns `501 NotImplemented` |

## Latest Measured Results (2027-01-02)

### Multi-Client Matrix (`compat/client-matrix/run.sh`)

All 7 tested third-party S3 clients pass with default settings against the
compiled server over HTTP and HTTPS, path-style and virtual-hosted addressing
(`--s3-domain s3.localhost`):

- **AWS CLI v2**: PASS (HTTP/HTTPS x path/vhost, default `aws-chunked`)
- **boto3 1.40**: PASS (HTTP/HTTPS x path/vhost + multipart, SigV2/V4 presigned, versioning, tagging, Object Lock, policy, CORS, SSE-S3/SSE-C)
- **AWS JS SDK v3**: PASS (HTTP/HTTPS x path/vhost, trailing slash, streamed upload, batch delete)
- **AWS Go SDK v2**: PASS (HTTP/HTTPS x path/vhost, default `aws-chunked`)
- **minio-go**: PASS (HTTP/HTTPS x path/vhost, trailing slash, signed `aws-chunked`)
- **rclone**: PASS (HTTP/HTTPS)
- **restic**: PASS (HTTP/HTTPS)

### `ceph/s3-tests` (`5b3987116eca0b4b8fa57d6b10f3db57bab196b6`, unfiltered 887 tests)

Run against `fbs-core` with `--default-object-ownership ObjectWriter` so
upstream legacy ACL tests execute alongside explicit `BucketOwnerEnforced`
tests. Full checklist:
[`compat/s3-tests/results/checklist.md`](../fbs-core/compat/s3-tests/results/checklist.md)
and [`compat/s3-tests/results/checklist.html`](../fbs-core/compat/s3-tests/results/checklist.html).

| Metric | v0.4.0 (`5beef36`) | Full Stack (`s3/compat-verification`) |
| --- | ---: | ---: |
| Total passed (all 887 collected) | 246 | 515 |
| Passed in AWS-passing subset (652 tests) | 209 (32.1%) | 459 (70.4%) |
| Passed in non-KMS AWS-passing subset (600 tests) | 209 (34.8%) | 459 (76.5%) |
| Multi-client matrix (default settings) | 1 / 7 | 7 / 7 |

## Key Architectural Differences From AWS S3

- **Single-node storage:** objects are stored on local disk (with optional NAS and Glacier tiers) indexed by embedded SQLite in WAL mode (`synchronous=NORMAL`). Cross-bucket replication runs on the same node; host durability relies on disk and backups.
- **Strong consistency:** SQLite transactions commit metadata atomically alongside durable file writes.
- **Auth model:** local Bearer tokens, SigV4, SigV2, resource grants, bucket policies, and optional ACLs without AWS IAM accounts or STS.
- **Local SSE master key:** SSE-S3 wraps per-object data encryption keys with `--encryption-key` / `FBS_ENCRYPTION_KEY` (or an auto-generated key file in `{data-dir}/.fbs-sse-master.key`) instead of AWS KMS.
