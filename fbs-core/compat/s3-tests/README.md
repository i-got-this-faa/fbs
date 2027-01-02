# S3 Compatibility Testing (`ceph/s3-tests`)

This directory tracks the [ceph/s3-tests](https://github.com/ceph/s3-tests) (MIT)
harness for `fbs-core`. Upstream tests are not vendored; `run.sh` clones the
pinned commit (`5b3987116eca0b4b8fa57d6b10f3db57bab196b6`) into `.workdir/` on
first use.

## Files

| Path | In git | Purpose |
| --- | --- | --- |
| `run.sh` | yes | Build/start `fbs-core`, provision SigV4 keys, run `ceph/s3-tests` (local venv or Docker) |
| `report.sh` | yes | Convert a pytest log into Markdown and HTML checklists |
| `markers.core` | yes | Default marker filter excluding `fails_on_aws` and AWS-only services |
| `markers.md` | yes | Rationale for each excluded marker |
| `patches/` | yes | Optional cleanup patch helper |
| `results/checklist.md` | yes | Latest recorded compatibility checklist (Markdown) |
| `results/checklist.html` | yes | Latest recorded compatibility checklist (HTML) |
| `results/last-run.log` | no (gitignored) | Full pytest log from the latest local run |
| `.workdir/` | no (gitignored) | Cloned suite, venv, temp server binary, and test DB |

## Prerequisites

- `go`, `git`, `curl`, `jq`, `python3`
- Either host `python3 -m venv` OR `docker` (`python:3.12-slim`). `run.sh` falls back to Docker automatically when `python3 -m venv` is unavailable, or force Docker with `--docker`.

## Quick Start

From the repository root:

```bash
# Run in-scope ceph/s3-tests against a managed temporary fbs-core server
./fbs-core/compat/s3-tests/run.sh --keep

# Force Docker Python runtime (useful on hosts without python3-venv)
./fbs-core/compat/s3-tests/run.sh --docker --keep

# Run unfiltered (all 887 tests in test_s3.py, test_headers.py, test_utils.py)
./fbs-core/compat/s3-tests/run.sh --full --docker

# Run a single test
./fbs-core/compat/s3-tests/run.sh -- s3tests/functional/test_s3.py::test_bucket_list_empty
```

## Object Ownership Mode

`fbs-core` defaults to `BucketOwnerEnforced` (matching AWS S3 since 2023).
Upstream `ceph/s3-tests` assumes buckets accept legacy ACLs by default, so
`run.sh` starts its temporary server with `--default-object-ownership ObjectWriter`
unless overridden via `--default-object-ownership BucketOwnerEnforced` or
`FBS_S3_TESTS_OBJECT_OWNERSHIP`.

## Environment Variables

| Variable | Meaning |
| --- | --- |
| `FBS_S3_TESTS_WORKDIR` | Override workdir (default `.workdir/`) |
| `FBS_S3_TESTS_REPO` | Suite git URL |
| `FBS_S3_TESTS_REF` | Full commit SHA or ref (default `5b3987116eca0b4b8fa57d6b10f3db57bab196b6`) |
| `FBS_S3_TESTS_DOCKER=1` | Run pytest inside `python:3.12-slim` container |
| `FBS_S3_TESTS_OBJECT_OWNERSHIP` | Managed server `--default-object-ownership` (default `ObjectWriter`) |
| `FBS_S3_TESTS_ENDPOINT` | External server URL for `--external` mode |
| `FBS_S3_TESTS_MAIN_*` / `ALT_*` / `TENANT_*` | External SigV4 keys |

## License

`ceph/s3-tests` is MIT licensed. Running it does not change `fbs-core`'s GPL-3.0 license.
