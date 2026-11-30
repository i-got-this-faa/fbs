# Contributing to FBS

Thanks for helping improve FBS. Keep changes focused, easy to review, and safe for people running single-node self-hosted deployments.

## Before opening an issue

- Read the [documentation](https://fbs.faaa.me/docs/) (also under `docs/`) and search existing [issues](https://github.com/i-got-this-faa/fbs/issues) first.
- Use the bug report template (`bug`) for reproducible defects.
- Use the feature request template (`enhancement`) for new ideas within FBS's single-node self-hosted scope.
- Open a blank issue with the `question` label for setup help and usage questions.
- Report security issues privately through [GitHub private vulnerability reporting](https://github.com/i-got-this-faa/fbs/security/advisories/new) instead of public issues.
- Redact secrets, tokens, credentials, hostnames, and private paths from logs or config.

## Repository layout

- `fbs-core/` — Go S3-compatible storage server and JSON Management API (`chi`, `modernc.org/sqlite`)
- `fbs-web/` — SvelteKit 2 / Svelte 5 dashboard (Vite, Tailwind 4, static adapter, Bun)
- `fbs-cli/` — Rust CLI (`fbs`, `clap`, edition 2024)
- `fbs-landing/` — Astro 6 landing and documentation site (reads markdown from repo-root `docs/`)
- `docs/` — Source of truth for documentation

## Development setup

Requirements (install what you need for the surface you are changing):

- Go 1.27+ (`fbs-core/`)
- Bun (`fbs-web/` and `fbs-landing/`)
- Node.js 22.12.0+ (`fbs-landing/`)
- Rust stable with edition 2024 support (`fbs-cli/`)
- Optional: Docker (container builds) and Nix (`fbs-core/` via `flake.nix`)

Run each surface locally:

```bash
# Storage server and Management API (defaults to 127.0.0.1:9000, ./fbs.db, ./data)
# Initial bootstrap is loopback-only: POST /api/setup/bootstrap
cd fbs-core
go run ./cmd/server
```

```bash
# Dashboard
cd fbs-web
bun install
bun run dev
```

```bash
# CLI
cd fbs-cli
cargo install --path .
```

```bash
# Landing and docs site (reads markdown from repo-root docs/)
cd fbs-landing
bun install
bun dev
```

For `fbs-core/` with Nix from the repository root:

```bash
nix develop
nix build
```

See [`docs/development.md`](docs/development.md) or the [Development guide](https://fbs.faaa.me/docs/development/) for additional workflow notes.

## Checks before a pull request

CI (`.github/workflows/ci.yml`) runs path-filtered checks on pull requests and pushes to `main`. Run the checks that match your change:

`fbs-core/`:

```bash
cd fbs-core
go test ./...
go test -race ./...
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
```

`fbs-web/`:

```bash
cd fbs-web
bun install
bun run test
bun run check
bun run lint
bun run build
```

`fbs-cli/`:

```bash
cd fbs-cli
cargo fmt --check
cargo test --locked
cargo clippy --locked --all-targets -- -D warnings
```

`fbs-landing/`:

```bash
cd fbs-landing
bun install
bun run check
bun run build
```

For `Dockerfile` or packaging changes, verify both image targets build locally:

```bash
docker build --target fbs -t fbs:local .
docker build --target fbs-core -t fbs-core:local .
```

## Branches and releases

- Open pull requests from feature branches targeting `main`.
- Public releases, container images (`ghcr.io/i-got-this-faa/fbs` and `ghcr.io/i-got-this-faa/fbs-core`), and CLI binaries are published from `v*` tags.

## Code guidelines

- Reuse existing handlers, utilities, components, and configuration before adding new ones.
- Follow the Svelte 5 patterns already used in `fbs-web/`.
- Update the matching files under `docs/` when changing configuration, S3 or Management API behavior, CLI commands, or operational guidance.
- Keep PRs small and explain user-facing behavior, upgrade impact, and rollback notes when relevant.
- Contributions are licensed under the GNU GPL v3.0 (`LICENSE`). Follow the [Code of Conduct](CODE_OF_CONDUCT.md) in all project spaces.
