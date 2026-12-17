# Storage-tier rollout: operator acceptance

Use this checklist for [#74](https://github.com/i-got-this-faa/fbs/issues/74). It describes release gates, not features available in every build. For shipped operations see [the S3 API](../docs/s3-api.md). A **class** is a client-visible contract; a **target** is a physical destination. Two targets can implement the same class. An S3 class header alone does not prove that bytes were placed on a NAS.

## Baseline before enabling a tier

Use a disposable bucket and a dedicated test endpoint/profile. This round trip writes one temporary object, compares actual bytes, and deletes that object only. Keep a copy of the fixture outside FBS for the later interruption checks. Never use production objects to test mount loss.

```bash
set -euo pipefail
: "${FBS_ENDPOINT:?set the test endpoint}" "${FBS_TEST_BUCKET:?set the disposable bucket}"
d=$(mktemp -d)
trap 'rm -rf -- "$d"' EXIT
key="tier-acceptance/$(basename "$d")"
s3() { aws --endpoint-url "$FBS_ENDPOINT" s3api "$@"; }
printf 'FBS storage-tier baseline\n' >"$d/source"
s3 put-object --bucket "$FBS_TEST_BUCKET" --key "$key" --body "$d/source"
s3 head-object --bucket "$FBS_TEST_BUCKET" --key "$key"
s3 get-object --bucket "$FBS_TEST_BUCKET" --key "$key" "$d/read-back"
cmp "$d/source" "$d/read-back"
s3 delete-object --bucket "$FBS_TEST_BUCKET" --key "$key"
```

If a command fails, the test key may remain; inspect it before deleting it. Repeat the read check on a fixture written **before** upgrading, not just a freshly created object. An omitted class on that object must still behave as STANDARD.

## Gates before advertising each capability

| Gate | What to verify on the candidate build |
| --- | --- |
| [#76](https://github.com/i-got-this-faa/fbs/issues/76) Single-part class semantics | PUT with each supported class and without a class. Check GET, HEAD and both listing formats; verify unknown classes fail without replacing an existing key. |
| [#77](https://github.com/i-got-this-faa/fbs/issues/77) Attached NAS | Explicitly map a class to a disposable mount, write a fixture, and independently verify its placement. With the mount unavailable, writes must fail clearly rather than fill the local directory underneath. Remount and compare bytes. |
| [#78](https://github.com/i-got-this-faa/fbs/issues/78) Multipart and copy | Compare single-part, completed multipart and copied objects. Verify the destination class and contents; an abandoned multipart upload must not create a visible object. |
| [#79](https://github.com/i-got-this-faa/fbs/issues/79) Lifecycle transition | Interrupt a transition before verifying the destination and again before deleting the source. Read after each interruption, restart and retry. Compare bytes, metadata and existing access grants. Race a new PUT to the same key: retry must not delete the newer object. |
| [#80](https://github.com/i-got-this-faa/fbs/issues/80) Archive restore | For each advertised archive class, verify the pre-restore read error, pending and restored responses, expiry, and read restrictions after expiry. Do not describe an ordinary NAS copy as archival restore. |

Record the build SHA, class-to-target mapping, exact requests and observed responses next to the relevant issue. Redact credentials. Passing the baseline is not evidence for a later gate. Google Drive is a separate integration, not a default tier.
