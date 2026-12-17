# Leaving MinIO For One Server: Fast Blob Storage Compared With Garage, SeaweedFS And RustFS

This page is for people who run MinIO, or planned to, on one VPS or one homelab machine and are now choosing a replacement. It compares Fast Blob Storage (FBS) with three projects that often come up as MinIO alternatives: [Garage](https://garagehq.deuxfleurs.fr/), [SeaweedFS](https://github.com/seaweedfs/seaweedfs), and [RustFS](https://github.com/rustfs/rustfs).

Statements about FBS link to the rest of this documentation. Statements about the other three projects stay general and follow how each project describes itself. Their feature sets change between releases, so check their docs before you decide. This page contains no benchmarks and no memory figures for any of the four projects.

## Short Answer

- Pick **FBS** if you want one S3-compatible server process next to your app on one machine, with object bytes stored as files on local disk and metadata in one SQLite database, and you do not need versioning, object lock, S3 ACLs, or bucket policies.
- Pick **Garage** if you want copies of your data on more than one machine, possibly in different locations.
- Pick **SeaweedFS** if you expect very large numbers of files, plan to grow by adding servers, or also want file-system style access next to S3.
- Pick **RustFS** if you want a feature set closer to MinIO's, such as versioning, object lock, IAM-style policies, replication, and a web console.

## What FBS Is

FBS (`fbs-core`) is a single-node, self-hosted object storage server with an S3-compatible HTTP API, written in Go. One server process owns one SQLite database and one data directory. Object bytes live on the local filesystem, and object, bucket, user, activity, and multipart state lives in SQLite. There is no clustering and no replication between servers. See [Architecture](./architecture.md) and [Storage And Metadata](./storage-and-metadata.md).

The project also ships a web dashboard (`fbs-web`), which the full Docker image serves on a second port from the same container, and a small CLI (`fbs`) for uploading files and printing share links. See [Quickstart](./quickstart.md).

## Comparison At A Glance

| Question | FBS | Garage | SeaweedFS | RustFS |
| --- | --- | --- | --- | --- |
| Deployment shape | One Go server process on one machine. Docker images for `linux/amd64` and `linux/arm64`, or build from source. | Ships as a single binary and is designed to run as a cluster across several machines and sites. | Master, volume, and filer components. Its README describes a `weed mini` mode that runs them in one process for a single node. | Distributed object store that also lists a single-node mode. |
| Copies on more than one machine | No. Durability is your disk plus your backups. | Yes, this is its core design. | Yes, it scales out and supports replication. | Yes, its README lists distributed mode and replication. |
| S3 API | Core bucket, object, copy, and multipart operations, SigV4 and presigned URLs, path-style requests, region `us-east-1`. | S3-compatible. Check its compatibility docs. | S3-compatible. Check its docs. | S3-compatible. Its README links a compatibility matrix. |
| Versioning and object lock | Not supported. | Check its docs. | Check its docs. | Listed as available in its README. |
| Access control | Admin and member roles, bucket ownership, and per-bucket grants managed through the Management API. No S3 ACLs or bucket policies. | Check its docs. | Check its docs. | Its README lists IAM and policies. |
| Sharing downloads | SigV4 presigned URLs, signed public URLs, and revocable short share links. | Check its docs. | Check its docs. | Check its docs. |
| Interrupted single-request upload | Never becomes a visible object. Leftover temp files are removed on the next start. | Check its docs. | Check its docs. | Check its docs. |

## Keeping Your S3 SDK Code

FBS speaks the S3 API, so code that already uses an AWS SDK or the AWS CLI usually needs only its connection settings changed:

- Endpoint URL: your FBS server, for example `http://127.0.0.1:9000`.
- Region: `us-east-1`.
- Addressing: path-style requests (`/{bucket}/{key}`).
- Credentials: the SigV4 access key ID and secret key returned once by the bootstrap call. See [Setup And Authentication](./setup-and-authentication.md).

AWS CLI, as in the [Quickstart](./quickstart.md):

```bash
export AWS_ACCESS_KEY_ID='paste-sigv4-access-key-id-here'
export AWS_SECRET_ACCESS_KEY='paste-sigv4-secret-key-here'
export AWS_DEFAULT_REGION='us-east-1'
aws configure set default.s3.addressing_style path

aws --endpoint-url http://127.0.0.1:9000 s3 ls
```

Python with boto3:

```python
import boto3
from botocore.config import Config

s3 = boto3.client(
    "s3",
    endpoint_url="http://127.0.0.1:9000",
    region_name="us-east-1",
    aws_access_key_id="paste-sigv4-access-key-id-here",
    aws_secret_access_key="paste-sigv4-secret-key-here",
    config=Config(s3={"addressing_style": "path"}),
)
```

JavaScript with the AWS SDK v3:

```typescript
import { S3Client } from '@aws-sdk/client-s3';

const s3 = new S3Client({
  endpoint: 'http://127.0.0.1:9000',
  region: 'us-east-1',
  forcePathStyle: true,
  credentials: {
    accessKeyId: 'paste-sigv4-access-key-id-here',
    secretAccessKey: 'paste-sigv4-secret-key-here'
  }
});
```

FBS does not support the following S3 features. Do not probe support on live data. Unsupported operations do not always return an error: an object tagging request can be treated as an ordinary object write or delete. See [Unsupported S3 Features](./s3-api.md#unsupported-s3-features):

- Bucket versioning and object version IDs in copy sources.
- ACL operations.
- Bucket CORS and bucket policy operations through S3 routes. CORS is configured on the server instead. See [Configuration](./configuration.md).
- Operations not listed in the [S3 API](./s3-api.md) reference, such as object lock.

Garage, SeaweedFS, and RustFS also offer S3-compatible APIs, so the same approach of changing the endpoint and credentials applies to them. Compare each project's S3 support list with the operations your code calls.

### Moving Data Out Of MinIO

FBS does not read MinIO's data directory. Use separate S3 clients for the source and destination endpoints, each with its own credentials. Create the destination bucket first. List the source bucket with paginated `ListObjectsV2`, then read each current object with `GetObject` and upload its bytes to FBS under the exact same key. Pass the source `Content-Type` and user metadata (`x-amz-meta-*`) explicitly to the destination upload, including when initiating a multipart upload for a large object. Do not use a destination-side `CopyObject` to copy from a different server.

Avoid downloading a bucket into a directory and re-uploading it: that drops the original `Content-Type` and custom metadata and cannot represent keys such as `a` and `a/b` together. Try the API-based copy on a small bucket first. Stop writes and deletes on MinIO before the final synchronization and verification, and keep them stopped until clients have switched to FBS. Compare exact keys, object sizes, and `HeadObject` metadata, and verify contents before retiring the source. If FBS rejects a key, report it and plan an explicit rename instead of silently skipping or rewriting it.

Bucket policies, ACLs, and old object versions do not carry over. Recreate access with users and grants through the [Management API](./management-api.md).

## Serving Downloads Without Cloud Egress Fees

All four projects are self-hosted, so with any of them you stop paying a cloud object store per GB of egress and per API request. You still pay whatever your VPS provider or home connection charges for traffic, so check your provider's bandwidth terms.

How FBS serves downloads from your own server:

- Object reads use Go's `http.ServeContent`, with range requests, `ETag`, `Last-Modified`, and conditional requests. Reads use `sendfile` where the platform supports it. See [S3 API](./s3-api.md) and [Architecture](./architecture.md).
- SigV4 presigned URLs let clients download without holding credentials.
- Signed public URLs at `/public/{bucket}/{key}` are available when `FBS_PUBLIC_READ_SIGNING_SECRET` is set (at least 32 bytes). Their default lifetime is `1h` and the maximum is `24h`. See [Operations](./operations.md#public-reads).
- Share links at `/s/{code}` are short and revocable, can have an optional expiry, and work without a signing secret. See [Quickstart](./quickstart.md).
- The `response-content-disposition` query parameter forces a browser download with a chosen filename.

For a public deployment, put FBS behind a reverse proxy that terminates TLS, because `fbs-core` serves plain HTTP. Set `FBS_PUBLIC_BASE_URL` to the external URL so generated links use it, and keep the proxy from rewriting signed headers, the path, or the query string. Configure the proxy to allow long transfers and to pass range requests and object headers through. See [Reverse Proxy Notes](./operations.md#reverse-proxy-notes) and [Transfer Timeout Policy](./configuration.md#transfer-timeout-policy). Authenticated S3 reads send `Cache-Control: private, max-age=0, must-revalidate` by default, which you can change with `FBS_S3_CACHE_CONTROL`.

## Idle Footprint

We have not published a measured idle memory figure for FBS, and this page does not quote figures for the other projects. Memory use depends on your workload, so measure each candidate on your own machine with your own data.

What FBS gives you to work with:

- One server process. There are no separate coordinator, volume, or gateway services to run.
- An in-memory metadata cache with a default budget of 512 MiB. The budget is an upper limit for the cache, not a measurement of what the process uses. Lower it with `FBS_METADATA_CACHE_SIZE` or `--metadata-cache-size`, or set it to `0` to turn the cache off. See [Configuration](./configuration.md).
- Stale multipart cleanup runs in the background every hour by default. Change the interval with `FBS_MULTIPART_CLEANUP_INTERVAL` (minimum `1m`).

To measure, run your normal workload and then check the process, for example with `docker stats fbs` for the Docker image or `ps -o rss= -p <pid>` for a native process. Do the same for Garage, SeaweedFS, or RustFS, and read their docs for stated hardware requirements and tuning options.

## What Happens To An Interrupted Upload

### Single-request uploads

A `PUT` becomes visible only after the whole body is on disk and the metadata commit succeeds. See [Object Writes](./storage-and-metadata.md#object-writes):

1. The request body is copied to a temporary file under `data/.tmp/`.
2. The temporary file is synced and renamed to a unique final path.
3. A SQLite write transaction checks any `If-Match` or `If-None-Match` condition and inserts or updates the object row.
4. When the upload replaces an existing object, the old file is deleted only after the new row is committed.

If the client disconnects or the server stops before step 3, no object row is written. The key keeps pointing at the previous version, or does not exist yet. If the metadata commit fails, the new file is deleted. Leftover files under `data/.tmp/` and files that no object row references are removed when the server next starts. See [Reconciliation](./storage-and-metadata.md#reconciliation).

When a client sends `Content-MD5`, a real `X-Amz-Content-SHA256`, or an `x-amz-checksum-*` header, FBS checks it while streaming. A mismatch rejects the upload before the metadata commit and deletes the new file. See [Checksums](./s3-api.md#checksums).

### Multipart uploads

Each part is written to its own file under `data/.tmp/multipart/{upload-id}/`. If a multipart upload stops halfway, the parts already uploaded stay in place and the upload stays active. A client that kept the upload ID can upload the missing parts, re-upload any part (the new part replaces the old one), and then complete or abort the upload. The object appears only when completion assembles the parts into a new file, syncs and renames it, and commits the object row in the same transaction that removes the upload. See [Multipart Storage](./storage-and-metadata.md#multipart-storage).

Uploads that are never completed are cleaned up in the background once they are older than `FBS_MULTIPART_TTL`, which defaults to `24h`. See [Stale Multipart Cleanup](./storage-and-metadata.md#stale-multipart-cleanup).

### Power loss

SQLite runs in WAL mode with `synchronous(NORMAL)`. SQLite [documents](https://www.sqlite.org/pragma.html#pragma_synchronous) that the database stays consistent in this mode, but the most recent transactions can roll back after a power loss or operating system crash. Keep backups of the SQLite database and the data directory together. See [Backup](./operations.md#backup).

For Garage, SeaweedFS, and RustFS, check their docs for how they handle a dropped upload and how they clean up unfinished multipart uploads.

## Where The Alternatives Fit Better

### Garage

Garage describes itself as an S3 object store that runs across multiple machines and datacenters over the internet and is built to tolerate network and disk failures. Choose it over FBS when you want your data copied to more than one machine, for example a few homelab nodes in different houses. FBS has no replication, so with FBS a lost disk means restoring from backup.

### SeaweedFS

SeaweedFS describes itself as a distributed storage system built to store billions of files and to grow by adding volume servers. Besides S3 it offers a POSIX file system, WebDAV, and other interfaces. Choose it over FBS when you expect very large numbers of files, need to grow past one machine, or want to mount the same storage as a file system.

### RustFS

RustFS describes itself as a distributed object store and lists features such as versioning, object lock, IAM and policies, bucket and site replication, lifecycle management, and a web console. Choose it over FBS when your code or your compliance needs depend on those features, because FBS does not implement versioning, object lock, ACLs, or bucket policies.

## Where FBS Fits Better

- You run one VPS or one homelab machine and want object storage next to your app on that machine.
- You want objects stored as files on local disk plus one SQLite database, and you back them up together.
- You use core S3 operations (buckets, objects, copy, multipart, presigned URLs) from existing SDK code.
- You want to hand out downloads with revocable share links or signed public URLs, managed from the dashboard or the Management API.
- You accept that there is no replication, versioning, or object lock.

## Next Steps

- [Quickstart](./quickstart.md): run FBS with Docker, bootstrap the first admin, and make S3 requests.
- [S3 API](./s3-api.md): the full list of supported operations and request behavior.
- [Storage And Metadata](./storage-and-metadata.md): how writes, deletes, and reconciliation work.
- [Operations](./operations.md): backups, reverse proxies, public reads, and troubleshooting.
