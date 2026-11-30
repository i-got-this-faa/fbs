# Security policy

## Supported versions

Security fixes are provided for the latest `0.3.x` release line only (current release: `v0.3.1`).

| Version | Supported |
| ------- | --------- |
| `0.3.x` | Yes       |
| `< 0.3` | No        |

## Report a vulnerability

Report suspected vulnerabilities through [GitHub private vulnerability reporting](https://github.com/i-got-this-faa/fbs/security/advisories/new).

Keep reports private while they are investigated. Use public GitHub Issues for ordinary bugs and support requests.

Include:

- The FBS version or commit SHA, container image tag or digest (`ghcr.io/i-got-this-faa/fbs` or `ghcr.io/i-got-this-faa/fbs-core`), and how you ran it (Docker, `go run ./cmd/server`, Nix, or the `fbs` CLI).
- Reproduction steps, the affected endpoint, dashboard route, or CLI command, and the impact.
- Required access, such as an unauthenticated request, loopback access, a scoped API key, or an authenticated dashboard session.
- A minimal example and sanitized logs when available.

Use disposable files, test buckets, and test credentials. Remove passwords, tokens, signing keys, hostnames, and personal files from the report.

## Versions and fixes

Check whether the issue is still present on the latest published `0.3.x` release. If you found an issue on an older version, include that version and whether it also affects the latest release.

Published fixes are listed in [FBS security advisories](https://github.com/i-got-this-faa/fbs/security/advisories) and [releases](https://github.com/i-got-this-faa/fbs/releases).
