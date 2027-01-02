#!/usr/bin/env bash
# Run ceph/s3-tests against a local fbs-core instance.
#
# Default: start a temporary server, provision SigV4 keys, run the in-scope
# subset of functional tests (markers.core) pinned to commit
# 5b3987116eca0b4b8fa57d6b10f3db57bab196b6.
#
# Usage:
#   ./fbs-core/compat/s3-tests/run.sh
#   ./fbs-core/compat/s3-tests/run.sh --docker
#   ./fbs-core/compat/s3-tests/run.sh --full --docker
#   ./fbs-core/compat/s3-tests/run.sh -- s3tests/functional/test_s3.py::test_bucket_list_empty
#   FBS_S3_TESTS_ENDPOINT=http://127.0.0.1:9000 \
#     FBS_S3_TESTS_MAIN_ACCESS_KEY=... FBS_S3_TESTS_MAIN_SECRET_KEY=... \
#     FBS_S3_TESTS_ALT_ACCESS_KEY=...  FBS_S3_TESTS_ALT_SECRET_KEY=... \
#     ./fbs-core/compat/s3-tests/run.sh --external
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MODULE_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
WORKDIR="${FBS_S3_TESTS_WORKDIR:-${SCRIPT_DIR}/.workdir}"
S3_TESTS_DIR="${WORKDIR}/s3-tests"
S3_TESTS_REPO="${FBS_S3_TESTS_REPO:-https://github.com/ceph/s3-tests.git}"
S3_TESTS_REF="${FBS_S3_TESTS_REF:-5b3987116eca0b4b8fa57d6b10f3db57bab196b6}"
OBJECT_OWNERSHIP="${FBS_S3_TESTS_OBJECT_OWNERSHIP:-ObjectWriter}"
MARKERS_FILE="${SCRIPT_DIR}/markers.core"
SERVER_BIN="${WORKDIR}/fbs-server"
SERVER_LOG="${WORKDIR}/fbs-server.log"
CONF_PATH="${WORKDIR}/s3tests.conf"
VENV_DIR="${WORKDIR}/venv"

MODE="core"       # core | full
EXTERNAL=0
KEEP_WORKDIR=0
USE_DOCKER="${FBS_S3_TESTS_DOCKER:-0}"
PYTEST_ARGS=()

log() { printf '==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Run ceph/s3-tests against fbs-core.

Options:
  --core                             Core marker filter (default). See markers.core.
  --full                             No marker filter; run test_s3.py, test_headers.py, test_utils.py.
  --docker                           Run pytest inside python:3.12-slim container.
  --default-object-ownership <mode>  Bucket ownership default for managed server (default: ObjectWriter).
  --external                         Do not start fbs-core; use FBS_S3_TESTS_* endpoint/keys.
  --keep                             Keep workdir (server data, logs, conf) after exit.
  -h, --help                         Show this help.

Any arguments after -- are passed directly to pytest.

Environment:
  FBS_S3_TESTS_WORKDIR           Working directory (default: compat/s3-tests/.workdir)
  FBS_S3_TESTS_REPO              s3-tests git URL
  FBS_S3_TESTS_REF               Pinned full commit SHA or ref (default: 5b3987116eca0b4b8fa57d6b10f3db57bab196b6)
  FBS_S3_TESTS_DOCKER            Set to 1 to force Docker execution
  FBS_S3_TESTS_OBJECT_OWNERSHIP  Managed server default object ownership (default: ObjectWriter)
  FBS_S3_TESTS_ENDPOINT          External mode endpoint, e.g. http://127.0.0.1:9000
  FBS_S3_TESTS_MAIN_ACCESS_KEY / FBS_S3_TESTS_MAIN_SECRET_KEY
  FBS_S3_TESTS_ALT_ACCESS_KEY  / FBS_S3_TESTS_ALT_SECRET_KEY
  FBS_S3_TESTS_TENANT_ACCESS_KEY / FBS_S3_TESTS_TENANT_SECRET_KEY  (optional)
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --core) MODE="core"; shift ;;
    --full) MODE="full"; shift ;;
    --docker) USE_DOCKER=1; shift ;;
    --default-object-ownership) OBJECT_OWNERSHIP="$2"; shift 2 ;;
    --external) EXTERNAL=1; shift ;;
    --keep) KEEP_WORKDIR=1; shift ;;
    -h|--help) usage; exit 0 ;;
    --) shift; PYTEST_ARGS+=("$@"); break ;;
    *) PYTEST_ARGS+=("$1"); shift ;;
  esac
done

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "required command not found: $1"
}

need_cmd git
need_cmd go
need_cmd python3
need_cmd curl
need_cmd jq

mkdir -p "${WORKDIR}"

SERVER_PID=""
cleanup() {
  local code=$?
  if [[ -n "${SERVER_PID}" ]] && kill -0 "${SERVER_PID}" 2>/dev/null; then
    log "stopping fbs-core (pid ${SERVER_PID})"
    kill "${SERVER_PID}" 2>/dev/null || true
    wait "${SERVER_PID}" 2>/dev/null || true
  fi
  if [[ "${KEEP_WORKDIR}" -eq 0 && "${EXTERNAL}" -eq 0 ]]; then
    if [[ "${code}" -eq 0 ]]; then
      rm -rf "${WORKDIR}/data" "${WORKDIR}/fbs.db" "${WORKDIR}/fbs.db-shm" "${WORKDIR}/fbs.db-wal" 2>/dev/null || true
    fi
  fi
  exit "${code}"
}
trap cleanup EXIT

clone_s3_tests() {
  if [[ ! -d "${S3_TESTS_DIR}/.git" ]]; then
    log "initializing s3-tests at ${S3_TESTS_DIR}"
    rm -rf "${S3_TESTS_DIR}"
    mkdir -p "${S3_TESTS_DIR}"
    git -C "${S3_TESTS_DIR}" init -q
    git -C "${S3_TESTS_DIR}" remote add origin "${S3_TESTS_REPO}"
  fi
  local current_sha=""
  current_sha="$(git -C "${S3_TESTS_DIR}" rev-parse HEAD 2>/dev/null || true)"
  if [[ "${current_sha}" != "${S3_TESTS_REF}" ]]; then
    log "fetching s3-tests ref ${S3_TESTS_REF}"
    git -C "${S3_TESTS_DIR}" fetch --depth 1 origin "${S3_TESTS_REF}" \
      || die "failed to fetch s3-tests ref ${S3_TESTS_REF}; use a full 40-character SHA, branch, or tag"
    git -C "${S3_TESTS_DIR}" checkout -q --detach FETCH_HEAD
  fi
  git -C "${S3_TESTS_DIR}" checkout -q -- .
  local resolved
  resolved="$(git -C "${S3_TESTS_DIR}" rev-parse HEAD)"
  log "s3-tests pinned at ${resolved}"
}

build_server() {
  log "building fbs-core server"
  (cd "${MODULE_ROOT}" && go build -o "${SERVER_BIN}" ./cmd/server)
}

pick_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

wait_http() {
  local url="$1"
  local tries="${2:-60}"
  local i
  for ((i = 1; i <= tries; i++)); do
    if curl -fsS "${url}" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.25
  done
  return 1
}

create_key() {
  local base_url="$1"
  local bearer="$2"
  local display_name="$3"
  local role="$4"
  curl -fsS -X POST "${base_url}/api/management/keys" \
    -H "Authorization: Bearer ${bearer}" \
    -H "Content-Type: application/json" \
    -d "{\"display_name\":\"${display_name}\",\"role\":\"${role}\"}"
}

write_conf() {
  local host="$1"
  local port="$2"
  local main_ak="$3"
  local main_sk="$4"
  local main_uid="$5"
  local main_name="$6"
  local alt_ak="$7"
  local alt_sk="$8"
  local alt_uid="$9"
  local alt_name="${10}"
  local tenant_ak="${11}"
  local tenant_sk="${12}"
  local tenant_uid="${13}"
  local tenant_name="${14}"
  local is_secure="${15:-False}"
  local ssl_verify="${16:-False}"

  cat >"${CONF_PATH}" <<EOF
[DEFAULT]
host = ${host}
port = ${port}
is_secure = ${is_secure}
ssl_verify = ${ssl_verify}

[fixtures]
bucket prefix = fbs-{random}-
iam name prefix = fbs-s3-tests-
iam path prefix = /fbs-s3-tests/

[s3 main]
display_name = ${main_name}
user_id = ${main_uid}
email = main@fbs.local
api_name = us-east-1
access_key = ${main_ak}
secret_key = ${main_sk}

[s3 alt]
display_name = ${alt_name}
user_id = ${alt_uid}
email = alt@fbs.local
access_key = ${alt_ak}
secret_key = ${alt_sk}

[s3 tenant]
display_name = ${tenant_name}
user_id = ${tenant_uid}
email = tenant@fbs.local
access_key = ${tenant_ak}
secret_key = ${tenant_sk}
tenant = fbs

[iam]
email = iam@fbs.local
user_id = ${main_uid}
access_key = ${main_ak}
secret_key = ${main_sk}
display_name = ${main_name}

[iam root]
access_key = ${main_ak}
secret_key = ${main_sk}
account_id = fbs
user_id = ${main_uid}
email = iam-root@fbs.local

[iam alt root]
access_key = ${alt_ak}
secret_key = ${alt_sk}
account_id = fbs-alt
user_id = ${alt_uid}
email = iam-alt-root@fbs.local
EOF
}

start_managed_server() {
  local port data_dir db_path
  port="$(pick_port)"
  data_dir="${WORKDIR}/data"
  db_path="${WORKDIR}/fbs.db"
  rm -rf "${data_dir}"
  rm -f "${db_path}" "${db_path}-shm" "${db_path}-wal"
  mkdir -p "${data_dir}"

  log "starting fbs-core on 127.0.0.1:${port} (default-object-ownership=${OBJECT_OWNERSHIP})"
  "${SERVER_BIN}" \
    --http-addr "127.0.0.1:${port}" \
    --data-dir "${data_dir}" \
    --db-path "${db_path}" \
    --default-object-ownership "${OBJECT_OWNERSHIP}" \
    --read-timeout 5m \
    --write-timeout 10m \
    --idle-timeout 5m \
    >"${SERVER_LOG}" 2>&1 &
  SERVER_PID=$!

  if ! wait_http "http://127.0.0.1:${port}/healthz" 80; then
    [[ -f "${SERVER_LOG}" ]] && tail -n 50 "${SERVER_LOG}" >&2 || true
    die "fbs-core did not become healthy (see ${SERVER_LOG})"
  fi

  log "bootstrapping admin"
  local bootstrap
  bootstrap="$(curl -fsS -X POST "http://127.0.0.1:${port}/api/setup/bootstrap" \
    -H "Content-Type: application/json" \
    -d '{"display_name":"s3-tests main"}')"

  local bearer main_ak main_sk main_uid main_name
  bearer="$(jq -r '.bearer_token' <<<"${bootstrap}")"
  main_ak="$(jq -r '.sigv4.access_key_id' <<<"${bootstrap}")"
  main_sk="$(jq -r '.sigv4.secret_key' <<<"${bootstrap}")"
  main_uid="$(jq -r '.key.id' <<<"${bootstrap}")"
  main_name="$(jq -r '.key.display_name' <<<"${bootstrap}")"

  [[ -n "${bearer}" && "${bearer}" != "null" ]] || die "bootstrap missing bearer_token"
  [[ -n "${main_ak}" && "${main_ak}" != "null" ]] || die "bootstrap missing sigv4 access key"

  log "creating alt (member) and tenant (member) keys"
  local alt_json tenant_json
  alt_json="$(create_key "http://127.0.0.1:${port}" "${bearer}" "s3-tests alt" "member")"
  tenant_json="$(create_key "http://127.0.0.1:${port}" "${bearer}" "s3-tests tenant" "member")"

  local alt_ak alt_sk alt_uid alt_name tenant_ak tenant_sk tenant_uid tenant_name
  alt_ak="$(jq -r '.sigv4.access_key_id' <<<"${alt_json}")"
  alt_sk="$(jq -r '.sigv4.secret_key' <<<"${alt_json}")"
  alt_uid="$(jq -r '.key.id' <<<"${alt_json}")"
  alt_name="$(jq -r '.key.display_name' <<<"${alt_json}")"
  tenant_ak="$(jq -r '.sigv4.access_key_id' <<<"${tenant_json}")"
  tenant_sk="$(jq -r '.sigv4.secret_key' <<<"${tenant_json}")"
  tenant_uid="$(jq -r '.key.id' <<<"${tenant_json}")"
  tenant_name="$(jq -r '.key.display_name' <<<"${tenant_json}")"

  write_conf "127.0.0.1" "${port}" \
    "${main_ak}" "${main_sk}" "${main_uid}" "${main_name}" \
    "${alt_ak}" "${alt_sk}" "${alt_uid}" "${alt_name}" \
    "${tenant_ak}" "${tenant_sk}" "${tenant_uid}" "${tenant_name}"

  ENDPOINT_DISPLAY="http://127.0.0.1:${port}"
}

use_external_server() {
  local endpoint host port
  endpoint="${FBS_S3_TESTS_ENDPOINT:-}"
  [[ -n "${endpoint}" ]] || die "--external requires FBS_S3_TESTS_ENDPOINT"

  local main_ak="${FBS_S3_TESTS_MAIN_ACCESS_KEY:-}"
  local main_sk="${FBS_S3_TESTS_MAIN_SECRET_KEY:-}"
  local alt_ak="${FBS_S3_TESTS_ALT_ACCESS_KEY:-}"
  local alt_sk="${FBS_S3_TESTS_ALT_SECRET_KEY:-}"
  local tenant_ak="${FBS_S3_TESTS_TENANT_ACCESS_KEY:-${alt_ak}}"
  local tenant_sk="${FBS_S3_TESTS_TENANT_SECRET_KEY:-${alt_sk}}"

  [[ -n "${main_ak}" && -n "${main_sk}" ]] || die "external mode needs FBS_S3_TESTS_MAIN_ACCESS_KEY/SECRET_KEY"
  [[ -n "${alt_ak}" && -n "${alt_sk}" ]] || die "external mode needs FBS_S3_TESTS_ALT_ACCESS_KEY/SECRET_KEY"

  local parsed
  parsed="$(python3 - "$endpoint" <<'PY'
from urllib.parse import urlparse
import sys
u = urlparse(sys.argv[1])
if not u.hostname:
    raise SystemExit("endpoint must include host, got: " + sys.argv[1])
port = u.port
if port is None:
    port = 443 if u.scheme == "https" else 80
print(u.hostname)
print(port)
print("True" if u.scheme == "https" else "False")
PY
)"
  host="$(printf '%s\n' "${parsed}" | sed -n '1p')"
  port="$(printf '%s\n' "${parsed}" | sed -n '2p')"
  is_secure="$(printf '%s\n' "${parsed}" | sed -n '3p')"
  local ssl_verify="True"
  if [[ "${is_secure}" == "False" ]]; then
    ssl_verify="False"
  fi

  write_conf "${host}" "${port}" \
    "${main_ak}" "${main_sk}" "external-main" "external main" \
    "${alt_ak}" "${alt_sk}" "external-alt" "external alt" \
    "${tenant_ak}" "${tenant_sk}" "external-tenant" "external tenant" \
    "${is_secure}" "${ssl_verify}"

  ENDPOINT_DISPLAY="${endpoint}"
}

detect_python_runtime() {
  if [[ "${USE_DOCKER}" == "1" ]]; then
    need_cmd docker
    return
  fi
  if python3 -m venv --help >/dev/null 2>&1 && python3 -c 'import ensurepip' >/dev/null 2>&1; then
    return
  fi
  if command -v docker >/dev/null 2>&1; then
    log "host python3-venv unavailable; falling back to Docker (python:3.12-slim)"
    USE_DOCKER=1
    return
  fi
  die "neither python3-venv nor docker is available to run ceph/s3-tests"
}

setup_python_venv() {
  log "preparing Python venv"
  if [[ ! -d "${VENV_DIR}" ]]; then
    python3 -m venv "${VENV_DIR}"
  fi
  # shellcheck disable=SC1091
  source "${VENV_DIR}/bin/activate"
  python -m pip install -q --upgrade pip
  python -m pip install -q -r "${S3_TESTS_DIR}/requirements.txt" pytest pytest-timeout
}

source "${SCRIPT_DIR}/lib/marker-expr.sh"

run_tests() {
  local args=(-v -p no:cacheprovider --timeout=60 -o addopts="")
  if [[ "${MODE}" == "core" ]]; then
    [[ -f "${MARKERS_FILE}" ]] || die "missing markers file: ${MARKERS_FILE}"
    local expr
    expr="$(build_marker_expr "${MARKERS_FILE}")"
    args+=(-m "${expr}")
  fi
  if [[ ${#PYTEST_ARGS[@]} -gt 0 ]]; then
    args+=("${PYTEST_ARGS[@]}")
  else
    args+=(s3tests/functional/test_s3.py s3tests/functional/test_headers.py s3tests/functional/test_utils.py)
  fi

  local results_dir="${SCRIPT_DIR}/results"
  local run_log="${results_dir}/last-run.log"
  mkdir -p "${results_dir}"

  log "endpoint: ${ENDPOINT_DISPLAY}"
  log "config:   ${CONF_PATH}"
  log "mode:     ${MODE} (docker=${USE_DOCKER})"

  local pytest_status=0
  set +e
  if [[ "${USE_DOCKER}" == "1" ]]; then
    docker run --rm --network host \
      -v "${S3_TESTS_DIR}:/suite:ro" \
      -v "${WORKDIR}:/w:ro" \
      -w /suite \
      -e S3TEST_CONF=/w/s3tests.conf \
      -e S3_USE_SIGV4=1 \
      python:3.12-slim sh -c '
        pip install -q -r requirements.txt pytest pytest-timeout >/dev/null 2>&1 &&
        exec python -m pytest "$@"
      ' -- "${args[@]}" 2>&1 | tee "${run_log}"
    pytest_status=${PIPESTATUS[0]}
  else
    # shellcheck disable=SC1091
    source "${VENV_DIR}/bin/activate"
    (
      cd "${S3_TESTS_DIR}"
      export S3TEST_CONF="${CONF_PATH}"
      export S3_USE_SIGV4=1
      python -m pytest "${args[@]}"
    ) 2>&1 | tee "${run_log}"
    pytest_status=${PIPESTATUS[0]}
  fi
  set -e

  log "run log:  ${run_log}"
  return "${pytest_status}"
}

detect_python_runtime
clone_s3_tests
if [[ "${EXTERNAL}" -eq 1 ]]; then
  use_external_server
else
  build_server
  start_managed_server
fi
if [[ "${USE_DOCKER}" != "1" ]]; then
  setup_python_venv
fi
run_tests
log "done"
