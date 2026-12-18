<p align="center">
  <img src="docs/assets/logo.svg" width="120" height="120" alt="FBS logo">
</p>

<h1 align="center">Fast Blob Storage (FBS)</h1>

<p align="center">
  Self-hosted, single-node, S3-compatible object storage for homelabs and small deployments.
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

FBS stores object bytes on the local filesystem and metadata in SQLite. It is built for single-server setups like homelabs and small VPS deployments without a cluster to run.

Coming from MinIO? Read [MinIO alternatives for a single server](https://fbs.faaa.me/docs/minio-alternatives/).

## What's included

- **S3-compatible API.** Path-style bucket, object, and multipart operations authenticated with AWS SigV4 or Bearer tokens ([API reference](https://fbs.faaa.me/docs/s3-api/)).
- **Storage tiers and lifecycle.** Route `STANDARD_IA` objects to verified NAS mounts, transition buckets to `STANDARD_IA` or AWS S3 Glacier Flexible Retrieval, and stage restores with `RestoreObject` ([NAS storage](https://fbs.faaa.me/docs/nas-storage/), [lifecycle transitions](https://fbs.faaa.me/docs/lifecycle-transitions/), [archive restores](https://fbs.faaa.me/docs/archive-restores/)).
- **Access control and sharing.** Per-bucket and prefix grants via the admin [Management API](https://fbs.faaa.me/docs/management-api/), revocable `/s/{code}` share links, and optional signed public URLs.
- **Web dashboard.** Browser UI for buckets, objects, keys, grants, share links, and opt-in direct Google Drive transfers.
- **CLI.** Standalone `fbs` binary for uploading files and printing share URLs from scripts ([CLI docs](fbs-cli/README.md)).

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

Save the returned `bearer_token` and SigV4 keys, then open `http://127.0.0.1:9001` and sign in with `bearer_token`.

For the backend-only image (`ghcr.io/i-got-this-faa/fbs-core:latest`), Docker Compose, Nix, running from source, and environment variables, see the [Quickstart](https://fbs.faaa.me/docs/quickstart/) and [Configuration](https://fbs.faaa.me/docs/configuration/) docs.

## CLI

Prebuilt `fbs` binaries for Linux, macOS, and Windows (amd64 and arm64) are on [GitHub Releases](https://github.com/i-got-this-faa/fbs/releases), or install from source with `cargo install --path fbs-cli`.

```bash
fbs login --server http://127.0.0.1:9000
fbs upload ./report.pdf
```

See [fbs-cli/README.md](fbs-cli/README.md) for commands and flags.

## Repository layout

- [`fbs-core/`](fbs-core/): Go storage server and Management API.
- [`fbs-web/`](fbs-web/): SvelteKit management dashboard.
- [`fbs-cli/`](fbs-cli/): Rust CLI.
- [`fbs-landing/`](fbs-landing/): Website and docs site.
- [`docs/`](docs/): Documentation source.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Development guide](https://fbs.faaa.me/docs/development/) for local setup and checks. Report security issues privately using [SECURITY.md](SECURITY.md).

## License

Licensed under the [GNU General Public License v3.0](LICENSE).
