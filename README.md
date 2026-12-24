<p align="center">
  <img src="docs/assets/banner.png" alt="FBS — Self-hosted S3 storage and CDN origin on one node." width="100%">
</p>

<p align="center">
  <a href="https://github.com/i-got-this-faa/fbs/actions/workflows/ci.yml"><img src="https://github.com/i-got-this-faa/fbs/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/i-got-this-faa/fbs" alt="License: GPL-3.0"></a>
  <a href="https://github.com/i-got-this-faa/fbs/releases"><img src="https://img.shields.io/github/v/release/i-got-this-faa/fbs" alt="Latest Release"></a>
  <a href="fbs-core/go.mod"><img src="https://img.shields.io/github/go-mod/go-version/i-got-this-faa/fbs?filename=fbs-core%2Fgo.mod" alt="Go Version"></a>
  <a href="https://github.com/i-got-this-faa/fbs/compare/v0.4.0...main"><img src="https://img.shields.io/github/commits-since/i-got-this-faa/fbs/latest" alt="Commits since latest release"></a>
  <a href="https://github.com/i-got-this-faa/fbs/commits/main"><img src="https://img.shields.io/github/last-commit/i-got-this-faa/fbs/main" alt="Last commit"></a>
  <a href="https://github.com/i-got-this-faa/fbs/issues"><img src="https://img.shields.io/github/issues/i-got-this-faa/fbs" alt="Open issues"></a>
</p>

<p align="center">
  <a href="https://fbs.faaa.me">Website</a> ·
  <a href="https://dash.fbs.faaa.me">Dashboard</a> ·
  <a href="https://fbs.faaa.me/docs/">Docs</a>
</p>

FBS stores object bytes on the local filesystem and metadata in SQLite. Built for single-server homelabs and small VPS deployments without a cluster to run. Coming from MinIO? Read [MinIO alternatives for a single server](https://fbs.faaa.me/docs/minio-alternatives/).

<p align="center">
  <img src="docs/assets/showcase.png" alt="FBS web dashboard on desktop and phone" width="100%">
</p>

## Benchmarks & footprint

Built for one machine with zero external services — a **15.3 MB** stripped Go binary (**38.1 MB** Alpine image) with embedded pure-Go SQLite and Linux `sendfile()` zero-copy reads.

<p align="center">
  <img src="docs/assets/benchmarks.png" alt="FBS single-node footprint and download throughput benchmarks vs MinIO and Garage" width="100%">
</p>

| Metric | **FBS** | MinIO | Garage v2.3.0 |
| --- | --- | --- | --- |
| **Idle RAM (RSS)** | **14.4 MB** *(19.9 MB loaded)* | 285.5 MiB | 40.8 MiB |
| **Idle threads** | **8** | 19 | 39 |
| **100 MB download** | **1,613 MB/s** (`62 ms`) | 928 MB/s (`108 ms`) | 405 MB/s (`247 ms`) |
| **10× concurrent 10 MB download** | **3,785 MB/s** (`26 ms`) | 2,100 MB/s (`48 ms`) | 1,208 MB/s (`83 ms`) |
| **100 MB upload** | 274 MB/s (`365 ms`) | **599 MB/s** (`167 ms`) | 546 MB/s (`183 ms`) |

<sub>Measured on a single-node Ryzen 5600H + NVMe over localhost with AWS SigV4 (median of 5 runs). Even on a 14-year-old Intel i3-2310M home server in Docker, FBS idles at **13.1 MB RSS** (15.5 MB under load) vs 283.3 MiB for MinIO. MinIO and Garage lead on raw uploads; FBS prioritizes tiny single-node footprint and fast zero-copy reads/CDN egress.</sub>

## What's included

- **S3-compatible API:** Path-style bucket, object, and multipart operations with AWS SigV4 or Bearer auth ([API reference](https://fbs.faaa.me/docs/s3-api/)).
- **Storage tiers and lifecycle:** Route `STANDARD_IA` objects to verified NAS mounts, transition buckets to `STANDARD_IA` or AWS S3 Glacier Flexible Retrieval, and stage restores with `RestoreObject` ([NAS storage](https://fbs.faaa.me/docs/nas-storage/), [lifecycle](https://fbs.faaa.me/docs/lifecycle-transitions/), [restores](https://fbs.faaa.me/docs/archive-restores/)).
- **Access control and sharing:** Per-bucket and prefix grants via the [Management API](https://fbs.faaa.me/docs/management-api/), revocable `/s/{code}` share links, and signed public URLs.
- **Web dashboard:** Browser UI for buckets, objects, keys, grants, share links, and opt-in direct Google Drive transfers.
- **CLI:** Standalone Rust `fbs` binary for uploading files and printing share URLs from scripts ([CLI docs](fbs-cli/README.md)).

## Quick start

Run the full image (S3 API on `9000`, dashboard on `9001`):

```bash
docker run -d \
  --name fbs \
  -p 9000:9000 \
  -p 9001:9001 \
  -v fbs-data:/var/lib/fbs \
  -e FBS_PUBLIC_BASE_URL=http://127.0.0.1:9000 \
  ghcr.io/i-got-this-faa/fbs:latest
```

Create the initial admin account from inside the container (bootstrap is loopback-only):

```bash
docker exec fbs wget -qO- \
  --header='Content-Type: application/json' \
  --post-data='{"display_name":"Admin User"}' \
  http://127.0.0.1:9000/api/setup/bootstrap
```

Save the returned `bearer_token` and SigV4 keys, then open `http://127.0.0.1:9001` and sign in with `bearer_token`. For the backend-only image (`ghcr.io/i-got-this-faa/fbs-core:latest`), Docker Compose, Nix, running from source, and environment variables, see [Quickstart](https://fbs.faaa.me/docs/quickstart/) and [Configuration](https://fbs.faaa.me/docs/configuration/).

## CLI

Prebuilt `fbs` binaries for Linux, macOS, and Windows (amd64 and arm64) are on [GitHub Releases](https://github.com/i-got-this-faa/fbs/releases), or install from source with `cargo install --path fbs-cli`.

```bash
fbs login --server http://127.0.0.1:9000
fbs upload ./report.pdf
```

See [fbs-cli/README.md](fbs-cli/README.md) for commands and flags.

## Development

`fbs-core/` is the Go storage server and Management API, `fbs-web/` is the SvelteKit dashboard, `fbs-cli/` is the Rust CLI, `fbs-landing/` is the website, and `docs/` holds the docs source. See [CONTRIBUTING.md](CONTRIBUTING.md), the [Development guide](https://fbs.faaa.me/docs/development/), and [SECURITY.md](SECURITY.md).

## License

Licensed under the [GNU General Public License v3.0](LICENSE).
