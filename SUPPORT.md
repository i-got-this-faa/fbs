# Support

Thanks for using FBS — the self-hosted S3-compatible storage server (`fbs-core`), SvelteKit dashboard (`fbs-web`), and Rust CLI (`fbs-cli`).

## Documentation

Start with the [FBS documentation](https://fbs.faaa.me/docs/) (source files live under `docs/` in this repository). The `operations` guide is a good first stop for troubleshooting.

| Guide | Covers |
| ----- | ------ |
| `quickstart` | Running FBS locally or with Docker |
| `configuration` | Server, storage, and runtime configuration |
| `setup-and-authentication` | Loopback bootstrap (`POST /api/setup/bootstrap`) and auth setup |
| `s3-api` | S3-compatible API endpoints and behavior |
| `management-api` | JSON Management API endpoints |
| `architecture` | Runtime components, request routing, and data consistency in `fbs-core` |
| `storage-and-metadata` | On-disk data (`./data`) and SQLite metadata (`./fbs.db`) |
| `operations` | Deployment practices, maintenance, and troubleshooting |
| `development` | Local development and checks across the monorepo |

## Getting help

1. Check the relevant documentation page above (especially `operations`).
2. Search existing [GitHub Issues](https://github.com/i-got-this-faa/fbs/issues) to see if your question has already been answered.
3. If you still need help, open a blank issue on [GitHub Issues](https://github.com/i-got-this-faa/fbs/issues/new/choose) and use the `question` label.

Redact secrets, tokens, keys, hostnames, and private paths before posting logs or config.

## Bug reports

Use the [Bug report](https://github.com/i-got-this-faa/fbs/issues/new?template=bug_report.yml) template (`bug` label) for reproducible defects in `fbs-core`, `fbs-web`, `fbs-cli`, or the Docker images.

Include:

- Your FBS version, commit SHA, or image tag (for example `ghcr.io/i-got-this-faa/fbs:v0.3.1` or `ghcr.io/i-got-this-faa/fbs-core:v0.3.1`)
- How you are running FBS (Docker, `go run ./cmd/server`, Nix, or the `fbs` CLI)
- Your OS and architecture
- Reproduction steps, expected behavior, and actual behavior
- Sanitized logs and relevant configuration

Note: the bucket name `public` is reserved by FBS.

## Feature requests

Use the [Feature request](https://github.com/i-got-this-faa/fbs/issues/new?template=feature_request.yml) template (`enhancement` label). Keep in mind that FBS is designed for single-node self-hosted deployments.

## Third-party S3 clients

FBS supports standard S3 clients alongside the built-in dashboard (`fbs-web`) and CLI (`fbs-cli`). When reporting compatibility issues with a third-party S3 client or SDK, include the client name, version, and the exact failing S3 operation so the behavior can be reproduced against `fbs-core`.

## Security issues

Do not open public issues for security vulnerabilities. Report them through [GitHub private vulnerability reporting](https://github.com/i-got-this-faa/fbs/security/advisories/new). See [SECURITY.md](SECURITY.md) for details.

## Related documents

- [CONTRIBUTING.md](CONTRIBUTING.md)
- [SECURITY.md](SECURITY.md)
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
