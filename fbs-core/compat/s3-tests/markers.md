# s3-tests Marker Filter

This document explains the default pytest marker expression in
[`markers.core`](./markers.core): what is kept in `--core` runs, what is excluded,
and why.

**Related product docs**

| Doc | Role |
| --- | --- |
| [`plan/future-todo.md`](../../plan/future-todo.md) | Stacked roadmap and measured compatibility results |
| [`plan/s3-compatibility.md`](../../plan/s3-compatibility.md) | Implemented surface vs AWS-only exclusions |
| [`docs/s3-api.md`](../../docs/s3-api.md) | Implemented S3 protocol reference |

## How the filter works

- `run.sh` (default `--core`) builds a pytest `-m` expression from `markers.core`.
- Lines starting with `#` and blank lines are ignored.
- Remaining lines are joined with ` and ` (every clause must match).
- Use `./fbs-core/compat/s3-tests/run.sh --full` to run without this filter.

## What `--core` keeps

`--core` exercises all implemented self-hosted S3 surfaces:

- Bucket CRUD, location, trailing slashes, and virtual-hosted addressing
- Object CRUD, `aws-chunked`, conditional writes/deletes, ranges, checksums, and `GetObjectAttributes`
- Multipart uploads (`Create`, `UploadPart`, `UploadPartCopy`, `ListParts`, `Complete`, `Abort`, `partNumber` reads)
- `ListObjects` v1/v2 and `ListObjectVersions`
- Presigned browser POST uploads, SigV4, and SigV2
- Bucket versioning, delete markers, tagging, lifecycle rules, and Object Lock (retention and legal hold)
- Bucket policies, Public Access Block, Object Ownership Controls, ACLs, anonymous access, and per-bucket CORS
- SSE-S3 default encryption, SSE-C, static website hosting, and server access logging

## Dropped markers (full list)

### Noise

| Marker | Why dropped |
| --- | --- |
| `fails_on_aws` | Upstream marks tests that also fail against real AWS S3. |

### AWS-only APIs and cloud services (out of scope)

| Marker | Why dropped |
| --- | --- |
| `appendobject` | S3 Express One Zone only. |
| `s3select` | AWS closed S3 Select to new customers in 2024. |
| `sns` | Requires external AWS SNS/SQS/Lambda brokers (FBS uses HTTP webhooks via `?notification`). |
| `cloud_transition` | Remote cloud tiering provider tests specific to Ceph RGW. |
| `cloud_restore` | Remote cloud restore provider tests specific to Ceph RGW. |
| `s3control` | AWS S3 Control / Access Points / Outposts API. |
| `bucket_logging_cleanup`, `fails_without_logging_rollover` | Ceph RGW logging rollover test fixtures. |

### AWS IAM / STS / multi-account control plane (out of scope)

FBS uses local keys/grants plus S3 bucket policies and ACLs rather than AWS IAM
users, roles, groups, STS temporary sessions, or multi-account tenancy.

| Marker | Why dropped |
| --- | --- |
| `user_policy`, `role_policy`, `group_policy`, `session_policy` | AWS IAM identity/session policies. |
| `iam_role`, `iam_user`, `iam_account`, `iam_cross_account`, `iam_tenant` | AWS IAM account/tenant control plane. |
| `test_of_sts`, `webidentity_test`, `abac_test` | AWS STS, OIDC federation, and IAM ABAC. |
