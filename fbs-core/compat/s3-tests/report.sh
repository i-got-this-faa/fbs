#!/usr/bin/env bash
# Build Markdown and HTML feature checklists from a pytest -v log produced by
# compat/s3-tests/run.sh (no local Python virtualenv required).
#
# Usage:
#   ./fbs-core/compat/s3-tests/report.sh [path/to/pytest.log] [--fails-on-aws path/to/fails_on_aws.txt]
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${SCRIPT_DIR}/results"
LOG=""
FAILS_ON_AWS=""
SUITE_SHA="${FBS_S3_TESTS_REF:-5b3987116eca0b4b8fa57d6b10f3db57bab196b6}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --fails-on-aws) FAILS_ON_AWS="$2"; shift 2 ;;
    --suite-sha) SUITE_SHA="$2"; shift 2 ;;
    -h|--help)
      echo "Usage: $0 [pytest.log] [--fails-on-aws fails_on_aws.txt] [--suite-sha SHA]"
      exit 0
      ;;
    *) LOG="$1"; shift ;;
  esac
done

if [[ -z "${LOG}" ]]; then
  LOG="${OUT_DIR}/last-run.log"
fi
[[ -f "${LOG}" ]] || { echo "log not found: ${LOG}" >&2; exit 1; }
mkdir -p "${OUT_DIR}"

python3 - "${LOG}" "${OUT_DIR}" "${FAILS_ON_AWS}" "${SUITE_SHA}" <<'PY'
import html as html_mod
import re
import sys
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path

log_path = Path(sys.argv[1])
out_dir = Path(sys.argv[2])
aws_fails_path = Path(sys.argv[3]) if sys.argv[3] else None
suite_sha = sys.argv[4]

aws_fails = set()
if aws_fails_path and aws_fails_path.is_file():
    aws_fails = {ln.strip() for ln in aws_fails_path.read_text(encoding="utf-8").splitlines() if "::" in ln}

status = {}
for line in log_path.read_text(errors="replace").splitlines():
    m = re.match(r"^(s3tests/\S+::\S+)\s+(PASSED|FAILED|ERROR|SKIPPED)\b", line)
    if m:
        status[m.group(1)] = m.group(2)
        continue
    m = re.match(r"^(FAILED|ERROR)\s+(s3tests/\S+::\S+)", line)
    if m and m.group(2) not in status:
        status[m.group(2)] = m.group(1)

RULES = [
    ("Versioning and delete markers", r"versioning|version|delete_marker"),
    ("Object Lock / retention / legal hold", r"object_lock|retention|legal_hold|lock"),
    ("Encryption (SSE-C, SSE-S3, SSE-KMS)", r"sse|encrypt|kms"),
    ("Bucket policy and Public Access Block", r"policy|public_access|block_public"),
    ("ACLs and object ownership", r"acl|grant|ownership|_owner"),
    ("Tagging", r"tagging|_tags?_|tag_"),
    ("Lifecycle", r"lifecycle"),
    ("CORS", r"cors"),
    ("Browser POST uploads", r"post_object|_post_"),
    ("Bucket logging", r"logging|_log_"),
    ("Checksums", r"checksum"),
    ("Conditional requests", r"cond|if_match|if_none|ifmatch|ifnonematch|modified"),
    ("Multipart", r"multipart|upload_part|part"),
    ("Copy", r"copy"),
    ("Listing", r"list|prefix|delimiter|marker|continuation|fetchowner|maxkeys|max_keys"),
    ("Anonymous / presigned / auth", r"anon|presign|auth|sig|expire|unsigned|aws2|aws4|header"),
    ("Bucket create / delete / head", r"bucket_(create|delete|head|recreate|get_location)|bucket_name|location"),
]

def area(nodeid: str) -> str:
    test_name = nodeid.split("::", 1)[-1].lower()
    for label, rx in RULES:
        if re.search(rx, test_name):
            return label
    return "Other object read/write"

by = defaultdict(lambda: {"PASSED": [], "FAILED": [], "ERROR": [], "SKIPPED": []})
aws_excluded = {"PASSED": 0, "FAILED": 0, "ERROR": 0, "SKIPPED": 0}
for nodeid, st in sorted(status.items()):
    if nodeid in aws_fails:
        aws_excluded[st] += 1
        continue
    by[area(nodeid)][st].append(nodeid.split("::", 1)[-1])

tot_pass = sum(len(d["PASSED"]) for d in by.values())
tot_fail = sum(len(d["FAILED"]) for d in by.values())
tot_err = sum(len(d["ERROR"]) for d in by.values())
tot_skip = sum(len(d["SKIPPED"]) for d in by.values())
tot_all = tot_pass + tot_fail + tot_err + tot_skip
now = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M UTC")

md = [
    "# S3 Compatibility Checklist",
    "",
    f"Generated {now} from pinned `ceph/s3-tests` commit `{suite_sha}`.",
    "",
    "## Summary (AWS-passing subset)",
    "",
    "| Metric | Count |",
    "| --- | ---: |",
    f"| Passed | {tot_pass} |",
    f"| Failed | {tot_fail} |",
    f"| Errors | {tot_err} |",
    f"| Skipped | {tot_skip} |",
    f"| Total in AWS-passing subset | {tot_all} |",
    f"| Pass rate | {100.0 * tot_pass / max(tot_all, 1):.1f}% |",
]
if aws_fails:
    md.append(f"| Excluded (`fails_on_aws`) | {sum(aws_excluded.values())} |")

md += [
    "",
    "## Feature Areas",
    "",
    "| Area | Pass | Fail | Error | Skip | Rate |",
    "| --- | ---: | ---: | ---: | ---: | ---: |",
]

rows = []
for label, d in sorted(by.items(), key=lambda kv: (-(len(kv[1]["FAILED"]) + len(kv[1]["ERROR"])), kv[0])):
    p, f, e, s = len(d["PASSED"]), len(d["FAILED"]), len(d["ERROR"]), len(d["SKIPPED"])
    t = p + f + e + s
    rate = 100.0 * p / max(t, 1)
    rows.append((label, p, f, e, s, t, rate, d))
    md.append(f"| {label} | {p} | {f} | {e} | {s} | {rate:.0f}% |")

md += ["", "Legend: `[x]` passed, `[ ]` failed, `[!]` error, `[-]` skipped", ""]
for label, p, f, e, s, t, rate, d in rows:
    md.append(f"## {label} ({p}/{t} passed)")
    md.append("")
    for x in d["PASSED"]:
        md.append(f"- [x] {x}")
    for x in d["FAILED"]:
        md.append(f"- [ ] {x}")
    for x in d["ERROR"]:
        md.append(f"- [!] {x}")
    for x in d["SKIPPED"]:
        md.append(f"- [-] {x}")
    md.append("")

(out_dir / "checklist.md").write_text("\n".join(md) + "\n", encoding="utf-8")

html = [
    "<!DOCTYPE html><html><head><meta charset='utf-8'><title>fbs-core S3 compatibility checklist</title>",
    "<style>body{font-family:ui-sans-serif,system-ui,sans-serif;max-width:960px;margin:2rem auto;padding:0 1rem;background:#fafafa;color:#111}table{border-collapse:collapse;width:100%;background:#fff;margin:1rem 0}th,td{border:1px solid #e5e5e5;padding:.45rem .6rem;text-align:left}td.num{text-align:right}.pass{color:#0a7}.fail{color:#c22}.err{color:#a60}details{background:#fff;border:1px solid #e5e5e5;border-radius:8px;padding:.75rem 1rem;margin:.75rem 0}summary{cursor:pointer;font-weight:600}ul{list-style:none;padding:0}li{font-family:ui-monospace,monospace;font-size:.82rem;padding:.15rem 0;border-bottom:1px solid #f0f0f0}</style></head><body>",
    "<h1>fbs-core S3 compatibility checklist</h1>",
    f"<p>Generated {now} from <code>ceph/s3-tests</code> commit <code>{html_mod.escape(suite_sha)}</code>.</p>",
    f"<p><strong class='pass'>{tot_pass} passed</strong>, <strong class='fail'>{tot_fail} failed</strong>, <strong class='err'>{tot_err} errors</strong>, {tot_skip} skipped out of {tot_all} ({100.0 * tot_pass / max(tot_all, 1):.1f}%).</p>",
    "<table><tr><th>Area</th><th>Pass</th><th>Fail</th><th>Error</th><th>Skip</th><th>Rate</th></tr>",
]
for label, p, f, e, s, t, rate, _ in rows:
    html.append(f"<tr><td>{html_mod.escape(label)}</td><td class='num pass'>{p}</td><td class='num fail'>{f}</td><td class='num err'>{e}</td><td class='num'>{s}</td><td class='num'>{rate:.0f}%</td></tr>")
html.append("</table>")
for label, p, f, e, s, t, rate, d in rows:
    html.append(f"<details><summary>{html_mod.escape(label)} ({p}/{t} passed)</summary><ul>")
    for x in d["PASSED"]:
        html.append(f"<li class='pass'>PASS {html_mod.escape(x)}</li>")
    for x in d["FAILED"]:
        html.append(f"<li class='fail'>FAIL {html_mod.escape(x)}</li>")
    for x in d["ERROR"]:
        html.append(f"<li class='err'>ERROR {html_mod.escape(x)}</li>")
    for x in d["SKIPPED"]:
        html.append(f"<li>SKIP {html_mod.escape(x)}</li>")
    html.append("</ul></details>")
html.append("</body></html>")
(out_dir / "checklist.html").write_text("\n".join(html) + "\n", encoding="utf-8")
print(f"Wrote {out_dir / 'checklist.md'} and {out_dir / 'checklist.html'}: {tot_pass}/{tot_all} passed ({100.0 * tot_pass / max(tot_all, 1):.1f}%)")
PY
