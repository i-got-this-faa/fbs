<p align="center">
  <img src="docs/assets/logo.svg" width="120" height="120" alt="FBS logo">
</p>

<h1 align="center">Fast Blob Storage (FBS)</h1>

<p align="center">
  Self-hosted, single-node, S3-compatible object storage for homelabs and small-to-medium deployments.
</p>

<p align="center">
  <a href="https://github.com/i-got-this-faa/fbs/actions/workflows/ci.yml"><img src="https://github.com/i-got-this-faa/fbs/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/i-got-this-faa/fbs" alt="License: GPL-3.0"></a>
  <a href="https://github.com/i-got-this-faa/fbs/releases"><img src="https://img.shields.io/github/v/release/i-got-this-faa/fbs" alt="Latest Release"></a>
  <a href="fbs-core/go.mod"><img src="https://img.shields.io/github/go-mod/go-version/i-got-this-faa/fbs?filename=fbs-core%2Fgo.mod" alt="Go Version"></a>
  <a href="https://github.com/i-got-this-faa/fbs/compare/v0.3.1...main"><img src="https://img.shields.io/github/commits-since/i-got-this-faa/fbs/latest" alt="Commits since latest release"></a>
  <a href="https://github.com/i-got-this-faa/fbs/commits/main"><img src="https://img.shields.io/github/last-commit/i-got-this-faa/fbs/main" alt="Last commit"></a>
  <a href="https://github.com/i-got-this-faa/fbs/issues"><img src="https://img.shields.io/github/issues/i-got-this-faa/fbs" alt="Open issues"></a>
</p>

<p align="center">
  <a href="https://fbs.faaa.me">Website</a> ·
  <a href="https://dash.fbs.faaa.me">Dashboard</a> ·
  <a href="https://fbs.faaa.me/docs/">Docs</a>
</p>

## What is FBS

Fast Blob Storage (FBS) is a self-hosted, single-node, S3-compatible object storage server designed for homelabs and small-to-medium deployments.

The core server (`fbs-core`) is written in Go using `chi` and `modernc.org/sqlite`. Object bytes are stored on the local filesystem. Metadata lives in SQLite WAL, with an in-memory LRU cache (512 MiB by default) in front of it. Reads use `sendfile` where supported. Writes are staged to disk first (`.tmp/UUID`, then renamed into place) before the SQLite commit, and orphaned files are reconciled automatically on startup.

This repository is the consolidated FBS monorepo (formerly `i-got-this-faa/fbs-core`) and includes the storage server, web management dashboard, Rust CLI, documentation, and landing site. For internals, see the [Architecture](https://fbs.faaa.me/docs/architecture/) and [Storage and Metadata](https://fbs.faaa.me/docs/storage-and-metadata/) docs.

Coming from MinIO? [Leaving MinIO for one server](https://fbs.faaa.me/docs/minio-alternatives/) compares FBS with Garage, SeaweedFS, and RustFS on a single VPS or homelab machine, including where each alternative fits better.

## Features

- **S3-compatible API**: Path-style requests targeting region `us-east-1`, authenticated via AWS SigV4 or Bearer tokens. See the [S3 API reference](https://fbs.faaa.me/docs/s3-api/).
- **Bucket operations**: `ListBuckets`, `CreateBucket`, `HeadBucket`, `GetBucketLocation`, `ListObjects` (v1), `ListObjectsV2`, `DeleteBucket` (empty buckets only; admin or owner), and `DeleteObjects`.
- **Object operations**: `Put`, `Get`, `Head`, `Delete`, and `Copy`, including byte ranges, conditional requests, and `response-content-disposition`.
- **Multipart uploads**: Create, upload part (part numbers `1`–`10000`, at least 5 MiB per part except the last by default), complete, and abort.
- **Checksums**: Validated when sent — `Content-MD5`, `X-Amz-Content-SHA256` (`UNSIGNED-PAYLOAD` allowed), `SHA1`, `SHA256`, `CRC32`, `CRC32C`, and `CRC64NVME`.
- **Access control**: Evaluated as admin, then bucket owner, then resource grant (with an optional key prefix), then deny. Grants are managed through the Management API rather than S3 ACLs or bucket policies.
- **Share links and signed public URLs**: Revocable share links at `/s/{code}` (no signing secret required), plus optional signed `/public/{bucket}/{key}` URLs when `FBS_PUBLIC_READ_SIGNING_SECRET` is configured (minimum 32 bytes). The bucket name `public` is reserved.
- **Management, setup, and health endpoints**: Admin JSON Management API at `/api/management`, loopback-only initial setup at `POST /api/setup/bootstrap`, and probes at `GET /healthz` and `GET /readyz`. See [Setup and Authentication](https://fbs.faaa.me/docs/setup-and-authentication/) and the [Management API](https://fbs.faaa.me/docs/management-api/).

## Monorepo layout

| Path | Description |
| --- | --- |
| [`fbs-core/`](fbs-core/) | Go 1.27 S3-compatible storage server and JSON Management API (`chi`, `modernc.org/sqlite`). |
| [`fbs-web/`](fbs-web/) | SvelteKit 2 / Svelte 5 management dashboard (Vite, Tailwind 4, static adapter, Bun). |
| [`fbs-cli/`](fbs-cli/) | Minimal Rust CLI (binary `fbs`, `clap`) for uploading files and printing revocable share links. |
| [`fbs-landing/`](fbs-landing/) | Astro 6 landing page and documentation site; renders Markdown from repo-root `docs/`. |
| [`docs/`](docs/) | Source-of-truth documentation for architecture, configuration, APIs, storage, operations, and development. |
| [`Dockerfile`](Dockerfile) | Multi-target container build for both the full image (`fbs`) and backend-only image (`fbs-core`). |
| [`flake.nix`](flake.nix) | Nix flake that builds `fbs-core` and provides a Go 1.27 development shell. |

## Quick start

### Docker

Multi-architecture images (`linux/amd64`, `linux/arm64`) are published to GHCR on `v*` tags via [`.github/workflows/docker-publish.yml`](.github/workflows/docker-publish.yml):

- `ghcr.io/i-got-this-faa/fbs` — full image with the API on port `9000` and web dashboard on port `9001`
- `ghcr.io/i-got-this-faa/fbs-core` — backend only on port `9000`

Start the full image with a persistent volume:

```bash
docker volume create fbs-data

docker run -d \
  --name fbs \
  -p 9000:9000 \
  -p 9001:9001 \
  -v fbs-data:/var/lib/fbs \
  -e FBS_PUBLIC_BASE_URL=http://127.0.0.1:9000 \
  ghcr.io/i-got-this-faa/fbs:latest
```

Container defaults set `FBS_HTTP_ADDR=0.0.0.0:9000`, `FBS_DB_PATH=/var/lib/fbs/fbs.db`, and `FBS_DATA_DIR=/var/lib/fbs/data`.

Bootstrap the initial admin account from inside the container (setup is loopback-only, and host requests over Docker port mapping are usually not loopback):

```bash
docker exec fbs wget -qO- \
  --header='Content-Type: application/json' \
  --post-data='{"display_name":"Admin User"}' \
  http://127.0.0.1:9000/api/setup/bootstrap
```

Save `bearer_token`, `sigv4.access_key_id`, and `sigv4.secret_key` from the response — they are returned once. Open the dashboard at `http://127.0.0.1:9001` and connect using the raw `bearer_token` (not the SigV4 keys).

Verify service health:

```bash
curl http://127.0.0.1:9000/healthz
curl http://127.0.0.1:9000/readyz
```

For the backend-only image, run `ghcr.io/i-got-this-faa/fbs-core:latest` with `--name fbs-core`, publish only `-p 9000:9000`, and run the bootstrap command via `docker exec fbs-core ...`.

To build images locally from this repository (the final Dockerfile stage is `fbs`; backend-only requires `--target`):

```bash
docker build --target fbs -t fbs:local .
docker build --target fbs-core -t fbs-core:local .
```

See [`docs/quickstart.md`](docs/quickstart.md) (or the [Quickstart guide](https://fbs.faaa.me/docs/quickstart/)) for a Docker Compose example, AWS CLI setup, and Bearer-token S3 requests.

### Nix

`flake.nix` builds `fbs-core` and provides a Go 1.27 development shell:

```bash
nix develop
nix build
```

### From source

Start the storage server (defaults to `127.0.0.1:9000`, `./fbs.db`, and `./data`):

```bash
cd fbs-core
go run ./cmd/server
```

Bootstrap the admin user over loopback:

```bash
curl -X POST http://127.0.0.1:9000/api/setup/bootstrap \
  -H 'Content-Type: application/json' \
  -d '{"display_name":"Admin User"}'
```

In a separate terminal, start the dashboard:

```bash
cd fbs-web
bun install
bun run dev
```

Point the dashboard at `http://127.0.0.1:9000` and paste the `bearer_token` returned by bootstrap.

## CLI

`fbs-cli` provides the `fbs` binary for uploading files and printing revocable share links.

### Install the CLI

Prebuilt binaries for Linux, macOS, and Windows (amd64 and arm64) are attached to [GitHub Releases](https://github.com/i-got-this-faa/fbs/releases), with SHA-256 checksums in `sha256sums.txt`. Download the asset for your platform from the latest published release and put `fbs` on your `PATH`:

| Platform | Asset |
| --- | --- |
| Linux x86_64 | [`fbs-linux-amd64`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-linux-amd64) |
| Linux arm64 | [`fbs-linux-arm64`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-linux-arm64) |
| macOS Intel | [`fbs-darwin-amd64`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-darwin-amd64) |
| macOS Apple Silicon | [`fbs-darwin-arm64`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-darwin-arm64) |
| Windows x86_64 | [`fbs-windows-amd64.exe`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-windows-amd64.exe) |
| Windows arm64 | [`fbs-windows-arm64.exe`](https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-windows-arm64.exe) |

```bash
curl -L -o fbs https://github.com/i-got-this-faa/fbs/releases/latest/download/fbs-linux-amd64
chmod +x fbs
```

To build from source:

```bash
cd fbs-cli
cargo install --path .
```

Then log in and upload a file:

```bash
fbs login --server http://127.0.0.1:9000
link="$(fbs upload ./report.pdf)"
```

Progress is written to `stderr` while `stdout` prints the share URL (or JSON with `--json`).

- **Commands**: `login`, `upload FILE`, `list [BUCKET]`, `link KEY`, `status`, `logout`
- **Flags**: `upload` and `link` accept `--bucket`, `--expires SECONDS` or `--permanent`, `--alias`, and `--json`. `upload` also accepts `--key` and `--content-type`. `list` accepts `--prefix`.
- **Credentials**: Stored in `$XDG_CONFIG_HOME/fbs/config.json` (fallback `~/.config/fbs/config.json`) and overridable with `FBS_URL` and `FBS_TOKEN`

## Configuration

`fbs-core` reads configuration from environment variables, overridden by CLI flags.

| Variable / Flag | Notes |
| --- | --- |
| `FBS_HTTP_ADDR` / `--http-addr` | API listen address (default `127.0.0.1:9000`; `0.0.0.0:9000` in container images). |
| `FBS_WEB_ADDR` / `--web-addr`, `FBS_WEB_DIR` / `--web-dir` | Optional dashboard server; must be set together and must differ from `http-addr`. The full image uses `0.0.0.0:9001` and `/srv/fbs-web`. |
| `FBS_DB_PATH` / `--db-path` | Path to the SQLite database (default `./fbs.db`; `/var/lib/fbs/fbs.db` in container images). |
| `FBS_DATA_DIR` / `--data-dir` | Directory for object bytes (default `./data`; `/var/lib/fbs/data` in container images). |
| `FBS_PUBLIC_BASE_URL` / `--public-base-url` | External base URL used in setup responses and signed public URLs. |
| `FBS_PUBLIC_READ_SIGNING_SECRET` / `--public-read-signing-secret` | Secret enabling signed `/public/{bucket}/{key}` URLs (minimum 32 bytes). |
| `FBS_CORS_ALLOWED_ORIGINS` / `--cors-allowed-origins` | Allowed browser origins (defaults include `localhost` and `127.0.0.1` on ports `3000`, `5173`, and `9001`). |
| `FBS_DEV` / `--dev` | Bypasses authentication for local development; loopback only. |

See the full [Configuration reference](https://fbs.faaa.me/docs/configuration/) and [Operations guide](https://fbs.faaa.me/docs/operations/) for all options.

## Development

CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs on pull requests and `main`, filtered by modified paths. Local checks per component:

- **`fbs-core/`**: `go test ./...`, `go test -race ./...`, `staticcheck`
- **`fbs-web/`**: `bun run test`, `bun run check`, `bun run lint`, `bun run build`
- **`fbs-cli/`**: `cargo fmt --check`, `cargo test`, `cargo clippy --all-targets -- -D warnings`
- **`fbs-landing/`**: `bun run check`, `bun run build`

See the [Development guide](https://fbs.faaa.me/docs/development/) for details.

## Contributing

Bug reports, feature discussions, and pull requests are welcome via [GitHub Issues](https://github.com/i-got-this-faa/fbs/issues). See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Development guide](https://fbs.faaa.me/docs/development/) before opening a PR.

Do not report security vulnerabilities in public issues. Use [GitHub Security Advisories](https://github.com/i-got-this-faa/fbs/security/advisories/new) as described in [SECURITY.md](SECURITY.md) to report them privately.

## License

FBS is licensed under the GNU General Public License v3.0. See [LICENSE](LICENSE).
