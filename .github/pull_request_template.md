## Summary

- 

## Change type

- [ ] `fbs-core` / Go
- [ ] `fbs-web` / SvelteKit
- [ ] `fbs-cli` / Rust
- [ ] `fbs-landing` or `docs/`
- [ ] Docker / CI

## Safety checklist

- [ ] I did not change release publishing in a way that casually replaces published GHCR `latest` or `v*` tags.
- [ ] I considered upgrade, rollback, permissions, storage (`./data`, `./fbs.db`), and configuration impact for single-node self-hosted deployments.
- [ ] I did not commit secrets, credentials, private paths, generated local files, or environment-specific config.
- [ ] I updated directly affected docs under `docs/`, or this change does not require docs.

## Verification

- [ ] `fbs-core/`: ran `go test ./...`, `go test -race ./...`, `go vet ./...`, and `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`, or this change does not affect `fbs-core`.
- [ ] `fbs-web/`: ran `bun run test`, `bun run check`, `bun run lint`, and `bun run build`, or this change does not affect `fbs-web`.
- [ ] `fbs-cli/`: ran `cargo fmt --check`, `cargo test --locked`, and `cargo clippy --locked --all-targets -- -D warnings`, or this change does not affect `fbs-cli`.
- [ ] `fbs-landing/`: ran `bun run check` and `bun run build`, or this change does not affect `fbs-landing` or `docs/`.
- [ ] Docker: verified `docker build --target fbs -t fbs:local .` and `docker build --target fbs-core -t fbs-core:local .`, or this change does not affect Docker packaging.

## Release notes

- [ ] User-facing change described for release notes.
- [ ] No release note needed.
