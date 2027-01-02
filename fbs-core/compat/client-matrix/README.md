# S3 Client Compatibility Matrix

Runs real third-party S3 clients against a compiled `fbs-core` server using their default settings across HTTP and HTTPS, path-style and virtual-hosted addressing (`--s3-domain s3.localhost`).

## Clients Covered

| Client | Modes | Coverage |
| --- | --- | --- |
| AWS CLI v2 | HTTP & HTTPS, path-style & virtual-hosted | `mb`, `cp` upload (`aws-chunked` default checksums), `ls`, `cp` download, `rm`, `rb` |
| boto3 | HTTP & HTTPS, path-style & virtual-hosted | Default upload, multipart + `PartNumber` + idempotent complete, HTTP metadata + `response-*`, SigV2 and SigV4 presigned URLs, versioning + delete markers, tagging, Object Lock, bucket policy + anonymous read + Public Access Block, CORS preflight, SSE-S3 default encryption, SSE-C + `Range` read |
| AWS JS SDK v3 | HTTP & HTTPS, path-style & virtual-hosted | Trailing-slash `CreateBucket`, streamed `PutObject`, `HeadObject`, `GetObject`, batch `DeleteObjects`, `DeleteBucket` |
| AWS Go SDK v2 | HTTP & HTTPS, path-style & virtual-hosted | Default `CreateBucket`, `PutObject` (`aws-chunked` checksums), `HeadObject`, `GetObject`, `DeleteObject`, `DeleteBucket` |
| minio-go | HTTP & HTTPS, path-style & virtual-hosted | `MakeBucket`, `BucketExists`, `PutObject` (signed `aws-chunked`), `StatObject`, `GetObject`, `RemoveObject`, `RemoveBucket` |
| rclone | HTTP & HTTPS | `mkdir`, `copy`, `ls`, `cat`, `purge` |
| restic | HTTP & HTTPS | `init`, `backup`, `snapshots`, `restore`, `check` |

## Usage

From the repository root:

```bash
./fbs-core/compat/client-matrix/run.sh
```

Options:

- `--binary /path/to/fbs`: Use an existing compiled server binary instead of building `./cmd/server`.
- `--keep`: Keep temporary workdir logs on exit.

## Prerequisites

- `go`, `python3`, `curl`, `jq`, `openssl`
- Host tools or Docker images:
  - `aws` or `amazon/aws-cli:latest`
  - Python `boto3` or `python:3.12-slim`
  - `node` + `@aws-sdk/client-s3` (installed automatically into `.workdir/jsv3` when `npm` or `bun` is available)
  - `rclone` or `rclone/rclone:latest`
  - `restic` or `restic/restic:latest`
