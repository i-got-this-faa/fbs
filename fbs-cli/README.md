# FBS CLI

A minimal, script-friendly Rust CLI for uploading files to `fbs-core` and printing revocable share links (`/s/{code}`).

## Workflow

Authenticate once with an FBS admin Bearer token:

```bash
cargo run -- login --server http://127.0.0.1:9000
```

Install the `fbs` binary locally with `cargo install --path .`.

Credentials are saved to `$XDG_CONFIG_HOME/fbs/config.json` (or `~/.config/fbs/config.json` when `XDG_CONFIG_HOME` is unset) with mode `0700`/`0600` on Unix. For scripts and CI, `FBS_URL` and `FBS_TOKEN` override the saved config.

Upload a file:

```bash
link="$(fbs upload ./report.pdf)"
```

Progress goes to stderr; stdout prints only the share URL (or JSON with `--json`).

## Commands

```text
fbs login [--server URL] [--token TOKEN]
fbs upload FILE [--bucket NAME] [--key KEY] [--expires SECONDS | --permanent] [--alias NAME] [--content-type TYPE] [--json]
fbs list [BUCKET] [--prefix PREFIX] [--json]
fbs link KEY [--bucket NAME] [--expires SECONDS | --permanent] [--alias NAME] [--json]
fbs status
fbs logout
```

`fbs upload --json` emits:

```json
{"code":"x7Kp2mQa9Z","url":"https://storage.example.com/s/x7Kp2mQa9Z","bucket":"uploads","key":"report.pdf","expires_at":"2026-08-12T12:00:00Z"}
```

With `--permanent`, `expires_at` is `null` and the link stays active until revoked.

## Development

```bash
cargo fmt --check
cargo test
cargo clippy --all-targets -- -D warnings
```
