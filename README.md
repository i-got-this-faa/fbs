# FBS

**FBS** is a self-hosted, lightweight object storage ecosystem designed for single-node deployments like homelabs and small-to-medium projects. It pairs an **AWS S3-compatible Go storage server** with a SvelteKit dashboard, a minimal Rust CLI, and an Astro documentation site in a single monorepo.

## Repository Layout

- [`fbs-core/`](./fbs-core/): Go 1.27 S3-compatible object storage server & Management API (SQLite WAL metadata, zero-copy `sendfile` filesystem storage, `chi` router).
- [`fbs-web/`](./fbs-web/): SvelteKit management dashboard.
- [`fbs-cli/`](./fbs-cli/): Minimal Rust CLI for uploading files and creating share links.
- [`fbs-landing/`](./fbs-landing/): Astro landing page and documentation site (reads directly from [`docs/`](./docs/)).
- [`docs/`](./docs/): Single source of truth documentation for architecture, configuration, APIs, storage, operations, and development.
- [`Dockerfile`](./Dockerfile) & [`flake.nix`](./flake.nix): Multi-target container builds (`fbs` full image on `:9000`/`:9001` and `fbs-core` backend-only image on `:9000`) and Nix build for `fbs-core`.

## Highlights

- **Core S3 API:** `PUT`, `GET`, `DELETE`, `HEAD`, bucket lifecycle, `ListObjectsV2`, multipart uploads, and real-time `Content-MD5` / `x-amz-checksum-*` verification.
- **Zero-Copy & Fast Metadata:** Uses OS page cache `sendfile()` for object reads and an in-memory LRU cache in front of SQLite WAL.
- **Unified Auth & Sharing:** Supports AWS SigV4 and Bearer tokens, loopback-only first-start bootstrap (`POST /api/setup/bootstrap`), revocable `/s/{code}` share links, and signed `/public/{bucket}/{key}` URLs.
- **Data Consistency:** Writes object bytes to disk first (`.tmp/UUID` → rename), commits SQLite metadata second, and reconciles orphaned files on startup.

## Quick Start

Run the server locally from source:

```bash
cd fbs-core
go run ./cmd/server
```

Bootstrap the initial admin from localhost:

```bash
curl -X POST http://127.0.0.1:9000/api/setup/bootstrap \
  -H 'Content-Type: application/json' \
  -d '{"display_name":"Admin User"}'
```

Run the dashboard:

```bash
cd fbs-web
bun install
bun run dev
```

For Docker setup, S3 usage, and operations, see [`docs/quickstart.md`](./docs/quickstart.md) and [`docs/README.md`](./docs/README.md).
