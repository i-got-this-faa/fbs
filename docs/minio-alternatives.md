# MinIO Alternatives for a Single Server: FBS vs. Garage, SeaweedFS, and RustFS

With [MinIO archived on GitHub](https://github.com/minio/minio) and no longer receiving updates, teams and homelab users running it on a single VPS or machine need a replacement. Four common options are **Fast Blob Storage (FBS)**, [Garage](https://garagehq.deuxfleurs.fr/), [SeaweedFS](https://github.com/seaweedfs/seaweedfs), and [RustFS](https://github.com/rustfs/rustfs).

This page compares how they differ in architecture, footprint, features, and licensing—no synthetic benchmarks. Feature sets change across releases, so verify anything critical against each project's docs before migrating.

## Quick Pick

- **Pick FBS** if you want a lightweight, zero-dependency single-node server (~15 MiB idle RSS for `fbs-core`, pure-Go SQLite + local disk) with bucket versioning, Object Lock, lifecycle rules, an optional web dashboard, and revocable share links, without cluster setup.
- **Pick Garage** if you want lightweight, geo-distributed replication across a few machines or sites, and don't need versioning, IAM policies, or a built-in web UI.
- **Pick SeaweedFS** if you need an Apache-2.0 store that scales out, handles huge file counts, or also exposes POSIX/WebDAV alongside S3.
- **Pick RustFS** if you want the closest feature match to MinIO (versioning, object lock, IAM/bucket policies, erasure coding, web console) under Apache-2.0.

## Side-by-Side Comparison

| Feature | FBS | Garage | SeaweedFS | RustFS |
| --- | --- | --- | --- | --- |
| **License** | GPL-3.0 | AGPL-3.0 | Apache-2.0 | Apache-2.0 |
| **Language** | Go | Rust | Go | Rust |
| **External dependencies** | None (single binary, embedded pure-Go SQLite) | None (single binary) | None in `weed mini` (multi-component in cluster mode) | None (single binary) |
| **Primary design** | Single-node | Geo-distributed cluster (runs single-node too) | Distributed FS + object store (`weed mini` for single-node) | Distributed MinIO-like store (runs single-node too) |
| **Container options** | Full (`fbs`, with dashboard) or slim (`fbs-core`, API only) | Single image (API/CLI) | Single binary / image | Single image |
| **Storage backend** | Local disk (opaque UUID files) + SQLite *(plus optional NAS / Glacier tiers)* | Custom local blocks + metadata DB | Master, volume, and filer servers | Local/distributed erasure-coded storage |
| **Replication / HA** | Local cross-bucket replication (single-node; rely on backups for host HA) | Yes (multi-node / multi-site) | Yes (replication & erasure coding) | Yes (replication & erasure coding) |
| **Built-in Web UI** | Optional (`fbs-web` in full image; omitted in `fbs-core`) | No (CLI / admin API; third-party UIs exist) | Yes | Yes |
| **S3 addressing** | Path-style & virtual-host (`--s3-domain`) | Path-style & virtual-host | Path-style & virtual-host | Path-style & virtual-host |
| **Versioning** | Yes | No (`GetBucketVersioning` stub only) | Yes | Yes |
| **Object Lock (WORM)** | Yes (`GOVERNANCE`, `COMPLIANCE`, legal hold) | No | API supported *(verify enforcement for your version)* | Yes |
| **Access control** | Roles, bucket owners, per-bucket/prefix grants, S3 bucket policies, Public Access Block, and ACLs | Per-bucket key grants (`read`/`write`/`owner`) via CLI/API | IAM, STS, and bucket policies | IAM and bucket policies |
| **S3 ACLs / bucket policies** | Yes (`BucketOwnerEnforced` default; optional ACLs) | No | Yes | Bucket policies only (no legacy ACLs) |
| **Public sharing** | Presigned URLs, signed public URLs (`/public/...`), revocable short links (`/s/{code}`), static website hosting (`--s3-website-domain`) | Presigned URLs, static website hosting | Presigned URLs, filer HTTP serving | Presigned URLs, bucket policies |

## What Stands Out for FBS (and What It Gives Up)

### Where FBS is simpler
- **Lightweight, zero external dependencies.** `fbs-core` compiles to a single Go binary with embedded pure-Go SQLite (`modernc.org/sqlite`)—no external database, broker, or cluster topology to run. It idles around **~15 MiB RSS** without the dashboard; the default 512 MiB metadata cache (`FBS_METADATA_CACHE_SIZE`) is an upper ceiling, not upfront memory, and can be lowered or set to `0`. See [Architecture](./architecture.md) and [Configuration](./configuration.md).
- **Full or headless image.** Run `ghcr.io/i-got-this-faa/fbs:latest` if you want the `fbs-web` dashboard included, or `ghcr.io/i-got-this-faa/fbs-core:latest` for the API-only slim image. See [Quickstart](./quickstart.md).
- **Sharing built in.** Alongside standard SigV4 presigned URLs, FBS supports signed public URLs and short, revocable `/s/{code}` share links (with optional expiry) from the dashboard, CLI, or Management API. See [Operations](./operations.md#public-reads).
- **Simple storage tiering.** On top of local disk, FBS supports routing to verified NAS mounts and lifecycle transitions to `STANDARD_IA` and AWS S3 `GLACIER`. See [NAS Storage](./nas-storage.md) and [Lifecycle Transitions](./lifecycle-transitions.md).

### Where FBS is intentionally limited
- **No clustering or replication.** If the disk dies, you restore from backup. Object bytes are stored under opaque UUID filenames (`data/{bucket}/{uuid}`), so always back up the SQLite database and data directory together. See [Storage And Metadata](./storage-and-metadata.md) and [Backup](./operations.md#backup).
- **SQLite power-loss policy.** SQLite runs in WAL mode with `synchronous=NORMAL`, so the database stays consistent across crashes, though the most recent committed writes can roll back on sudden power loss.
- **No AWS KMS or AWS-only cloud services.** FBS supports SSE-S3 (`AES256`) and SSE-C chunked AES-256-GCM encryption, webhook event notifications, static website hosting, access logging, and cross-bucket replication, while returning `501 NotImplemented` for AWS KMS and AWS-only APIs. All 7 tested third-party S3 clients (`aws` CLI v2, `boto3`, AWS JS SDK v3, AWS Go SDK v2, `minio-go`, `rclone`, `restic`) pass the compatibility matrix over HTTP and HTTPS. See [S3 API](./s3-api.md) for the full supported list.
- **Plain HTTP only.** Put FBS behind a reverse proxy (Caddy, Nginx, Traefik) for TLS termination and set `FBS_PUBLIC_BASE_URL`. See [Reverse Proxy Notes](./operations.md#reverse-proxy-notes).

> **Unsupported S3 subresources:** Unsupported bucket and object subresources (such as `?select` or `?torrent`) return `501 NotImplemented` instead of mutating objects or buckets.

## Migrating From MinIO to FBS

FBS cannot read MinIO's data directory directly, so copy objects over the S3 API:

1. Start FBS, create your target buckets, and recreate access as users/grants via the [Management API](./management-api.md) (MinIO policies, ACLs, and old object versions do not transfer).
2. Copy buckets S3-to-S3 using a tool like `rclone` (or separate S3 SDK clients) so `Content-Type` and `x-amz-meta-*` metadata are preserved. Avoid downloading to a local folder and re-uploading—that drops metadata and breaks overlapping keys like `a` and `a/b`.
3. Pause writes on MinIO, run a final sync, and verify key counts and sizes (note FBS's [key rules](./s3-api.md#object-key-rules) and path-style addressing).
4. Point your app's S3 client at FBS's endpoint with `region: us-east-1` and path-style addressing enabled, then retire MinIO. See [Quickstart](./quickstart.md) and [Setup And Authentication](./setup-and-authentication.md) for client setup.
