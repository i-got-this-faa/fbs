#!/usr/bin/env bash
# Run the multi-client S3 compatibility matrix against a compiled fbs-core server
# across HTTP and HTTPS, path-style and virtual-hosted addressing (--s3-domain localhost).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MODULE_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
WORKDIR="${FBS_CLIENT_MATRIX_WORKDIR:-${SCRIPT_DIR}/.workdir}"
BINARY=""
KEEP=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --binary) BINARY="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help)
      echo "Usage: $0 [--binary /path/to/fbs] [--keep]"
      exit 0
      ;;
    *) echo "unknown flag: $1" >&2; exit 2 ;;
  esac
done

mkdir -p "${WORKDIR}"
RUN_DIR="$(mktemp -d "${WORKDIR}/run-XXXXXX")"

SERVER_PID=""
PROXY_PID=""
cleanup() {
  local code=$?
  for pid in "${PROXY_PID}" "${SERVER_PID}"; do
    if [[ -n "${pid}" ]] && kill -0 "${pid}" 2>/dev/null; then
      kill "${pid}" 2>/dev/null || true
      wait "${pid}" 2>/dev/null || true
    fi
  done
  if [[ "${KEEP}" -eq 0 ]]; then
    rm -rf "${RUN_DIR}"
  else
    echo "Kept run directory: ${RUN_DIR}"
  fi
  exit "${code}"
}
trap cleanup EXIT

if [[ -z "${BINARY}" ]]; then
  BINARY="${RUN_DIR}/fbs"
  echo "==> Building fbs-core server"
  (cd "${MODULE_ROOT}" && go build -o "${BINARY}" ./cmd/server)
fi

pick_port() {
  python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

HTTP_PORT="$(pick_port)"
HTTPS_PORT="$(pick_port)"

echo "==> Starting fbs-core on 127.0.0.1:${HTTP_PORT} (--s3-domain s3.localhost)"
"${BINARY}" \
  --http-addr "127.0.0.1:${HTTP_PORT}" \
  --data-dir "${RUN_DIR}/data" \
  --db-path "${RUN_DIR}/fbs.db" \
  --s3-domain "s3.localhost" \
  --read-timeout 5m \
  --write-timeout 10m \
  --idle-timeout 5m \
  >"${RUN_DIR}/server.log" 2>&1 &
SERVER_PID=$!

for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${HTTP_PORT}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.25
done
curl -fsS "http://127.0.0.1:${HTTP_PORT}/healthz" >/dev/null

echo "==> Generating loopback TLS certificate (127.0.0.1, ::1, s3.localhost, *.s3.localhost)"
cat >"${RUN_DIR}/tls.cnf" <<'EOF'
[req]
default_bits = 2048
prompt = no
default_md = sha256
distinguished_name = dn
x509_extensions = v3_ext
[dn]
CN = s3.localhost
[v3_ext]
basicConstraints = critical,CA:TRUE
keyUsage = critical,digitalSignature,keyEncipherment,keyCertSign
extendedKeyUsage = serverAuth
subjectAltName = DNS:localhost,DNS:s3.localhost,DNS:*.s3.localhost,IP:127.0.0.1,IP:::1
EOF
openssl req -x509 -newkey rsa:2048 -nodes -days 2 \
  -config "${RUN_DIR}/tls.cnf" \
  -keyout "${RUN_DIR}/tls.key" \
  -out "${RUN_DIR}/tls.crt" >/dev/null 2>&1

cat >"${RUN_DIR}/proxy.py" <<'PY'
import socket, ssl, sys, threading

http_port = int(sys.argv[1])
https_port = int(sys.argv[2])
cert_path, key_path = sys.argv[3], sys.argv[4]

ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(cert_path, key_path)

def pipe(a, b):
    try:
        while (chunk := a.recv(65536)):
            b.sendall(chunk)
    except OSError:
        pass
    finally:
        for sock in (a, b):
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            try:
                sock.close()
            except OSError:
                pass

def bridge(client, use_tls):
    try:
        if use_tls:
            client = ctx.wrap_socket(client, server_side=True)
        upstream = socket.create_connection(("127.0.0.1", http_port), timeout=10)
    except OSError:
        try:
            client.close()
        except OSError:
            pass
        return
    threading.Thread(target=pipe, args=(client, upstream), daemon=True).start()
    pipe(upstream, client)

def serve(addr, family, use_tls):
    srv = socket.socket(family, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    if family == socket.AF_INET6:
        srv.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    srv.bind(addr)
    srv.listen(128)
    while True:
        conn, _ = srv.accept()
        threading.Thread(target=bridge, args=(conn, use_tls), daemon=True).start()

threads = [
    threading.Thread(target=serve, args=(("127.0.0.1", https_port), socket.AF_INET, True), daemon=True),
]
try:
    s6 = socket.socket(socket.AF_INET6, socket.SOCK_STREAM)
    s6.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s6.bind(("::1", 0))
    s6.close()
    threads.append(threading.Thread(target=serve, args=(("::1", http_port), socket.AF_INET6, False), daemon=True))
    threads.append(threading.Thread(target=serve, args=(("::1", https_port), socket.AF_INET6, True), daemon=True))
except OSError:
    pass

for t in threads:
    t.start()
for t in threads:
    t.join()
PY
python3 "${RUN_DIR}/proxy.py" "${HTTP_PORT}" "${HTTPS_PORT}" "${RUN_DIR}/tls.crt" "${RUN_DIR}/tls.key" >"${RUN_DIR}/proxy.log" 2>&1 &
PROXY_PID=$!
sleep 0.5

echo "==> Bootstrapping admin SigV4 credentials"
BOOT_JSON="$(curl -fsS -X POST "http://127.0.0.1:${HTTP_PORT}/api/setup/bootstrap" \
  -H 'Content-Type: application/json' \
  -d '{"display_name":"client-matrix"}')"
export CM_ACCESS_KEY="$(jq -r '.sigv4.access_key_id' <<<"${BOOT_JSON}")"
export CM_SECRET_KEY="$(jq -r '.sigv4.secret_key' <<<"${BOOT_JSON}")"
export CM_HTTP_ENDPOINT="http://127.0.0.1:${HTTP_PORT}"
export CM_HTTPS_ENDPOINT="https://127.0.0.1:${HTTPS_PORT}"
export CM_HTTP_VHOST_ENDPOINT="http://s3.localhost:${HTTP_PORT}"
export CM_HTTPS_VHOST_ENDPOINT="https://s3.localhost:${HTTPS_PORT}"
export CM_CA_CERT="${RUN_DIR}/tls.crt"

FAILURES=0
RESULTS_FILE="${RUN_DIR}/results.txt"
: >"${RESULTS_FILE}"

record() {
  local name="$1" status="$2" detail="$3"
  printf "| %s | %s | %s |\n" "${name}" "${status}" "${detail}" | tee -a "${RESULTS_FILE}"
  if [[ "${status}" == "FAIL" ]]; then
    FAILURES=$((FAILURES + 1))
  fi
}

echo ""
echo "| Client | Result | Details |"
echo "| --- | --- | --- |"

# 1. boto3
run_boto3() {
  if python3 -c "import boto3" >/dev/null 2>&1; then
    python3 "${SCRIPT_DIR}/probes/boto3_probe.py"
  else
    docker run --rm --network host \
      -v "${SCRIPT_DIR}/probes:/probes:ro" \
      -v "${RUN_DIR}:${RUN_DIR}:ro" \
      -e CM_HTTP_ENDPOINT -e CM_HTTPS_ENDPOINT -e CM_HTTP_VHOST_ENDPOINT -e CM_HTTPS_VHOST_ENDPOINT \
      -e CM_ACCESS_KEY -e CM_SECRET_KEY -e CM_CA_CERT \
      python:3.12-slim sh -c 'pip install -q boto3 >/dev/null && python3 /probes/boto3_probe.py'
  fi
}
if out="$(run_boto3 2>&1)"; then
  record "boto3" "PASS" "HTTP/HTTPS x path/vhost + multipart, SigV2/V4 presigned, versioning, tags, Object Lock, policy, CORS, SSE-S3/SSE-C"
else
  echo "${out}" >&2
  record "boto3" "FAIL" "See stderr output"
fi

# 2. AWS CLI v2
run_awscli_mode() {
  local label="$1" ep="$2" style="$3" ca_flag="$4"
  local bucket="cm-awscli-${label}"
  local sample="${RUN_DIR}/aws-${label}.txt"
  local dl="${RUN_DIR}/aws-${label}-dl.txt"
  printf 'aws-cli payload %s %04096d\n' "${label}" 42 >"${sample}"
  local cfg_dir="${RUN_DIR}/awscfg-${label}"
  mkdir -p "${cfg_dir}"
  cat >"${cfg_dir}/config" <<EOF
[default]
region = us-east-1
s3 =
    addressing_style = ${style}
EOF
  if command -v aws >/dev/null 2>&1; then
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 mb "s3://${bucket}" >/dev/null
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 cp "${sample}" "s3://${bucket}/file.txt" >/dev/null
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 ls "s3://${bucket}/" | grep -q "file.txt"
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 cp "s3://${bucket}/file.txt" "${dl}" >/dev/null
    cmp -s "${sample}" "${dl}"
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 rm "s3://${bucket}/file.txt" >/dev/null
    AWS_CONFIG_FILE="${cfg_dir}/config" AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" AWS_EC2_METADATA_DISABLED=true \
      aws --endpoint-url "${ep}" ${ca_flag} s3 rb "s3://${bucket}" >/dev/null
  else
    docker run --rm --network host --user "$(id -u):$(id -g)" --entrypoint sh \
      -v "${RUN_DIR}:${RUN_DIR}" \
      -e AWS_CONFIG_FILE="${cfg_dir}/config" \
      -e AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" \
      -e AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" \
      -e AWS_EC2_METADATA_DISABLED=true \
      amazon/aws-cli:latest -ec "
        aws --endpoint-url '${ep}' ${ca_flag} s3 mb 's3://${bucket}' >/dev/null
        aws --endpoint-url '${ep}' ${ca_flag} s3 cp '${sample}' 's3://${bucket}/file.txt' >/dev/null
        aws --endpoint-url '${ep}' ${ca_flag} s3 ls 's3://${bucket}/' | grep -q 'file.txt'
        aws --endpoint-url '${ep}' ${ca_flag} s3 cp 's3://${bucket}/file.txt' '${dl}' >/dev/null
        aws --endpoint-url '${ep}' ${ca_flag} s3 rm 's3://${bucket}/file.txt' >/dev/null
        aws --endpoint-url '${ep}' ${ca_flag} s3 rb 's3://${bucket}' >/dev/null
      "
    cmp -s "${sample}" "${dl}"
  fi
}
if out="$(
  run_awscli_mode "http-path" "${CM_HTTP_ENDPOINT}" "path" "" &&
  run_awscli_mode "https-path" "${CM_HTTPS_ENDPOINT}" "path" "--ca-bundle ${CM_CA_CERT}" &&
  run_awscli_mode "http-vhost" "${CM_HTTP_VHOST_ENDPOINT}" "virtual" "" &&
  run_awscli_mode "https-vhost" "${CM_HTTPS_VHOST_ENDPOINT}" "virtual" "--ca-bundle ${CM_CA_CERT}"
)" 2>&1; then
  record "AWS CLI v2" "PASS" "HTTP/HTTPS x path/vhost (default aws-chunked checksums)"
else
  echo "${out}" >&2
  record "AWS CLI v2" "FAIL" "See stderr output"
fi

# 3. AWS JS SDK v3
run_jsv3() {
  local js_dir="${WORKDIR}/jsv3"
  mkdir -p "${js_dir}"
  if [[ ! -d "${js_dir}/node_modules/@aws-sdk/client-s3" ]]; then
    if [[ -d "/tmp/fbs-verify/jsv3/node_modules/@aws-sdk/client-s3" ]]; then
      cp -a /tmp/fbs-verify/jsv3/node_modules "${js_dir}/node_modules"
    else
      cat >"${js_dir}/package.json" <<'EOF'
{"name":"fbs-cm-jsv3","private":true,"dependencies":{"@aws-sdk/client-s3":"^3.900.0"}}
EOF
      if command -v bun >/dev/null 2>&1; then
        (cd "${js_dir}" && bun install --silent)
      else
        (cd "${js_dir}" && npm install --silent --no-audit --no-fund)
      fi
    fi
  fi
  cp "${SCRIPT_DIR}/probes/jsv3_probe.mjs" "${js_dir}/probe.mjs"
  NODE_EXTRA_CA_CERTS="${CM_CA_CERT}" node "${js_dir}/probe.mjs"
}
if out="$(run_jsv3 2>&1)"; then
  record "AWS JS SDK v3" "PASS" "HTTP/HTTPS x path/vhost (trailing slash, streamed upload, batch delete)"
else
  echo "${out}" >&2
  record "AWS JS SDK v3" "FAIL" "See stderr output"
fi

# 4 & 5. AWS Go SDK v2 & minio-go
if out="$(cd "${SCRIPT_DIR}/probes/go-probes" && CM_GO_PROBE=aws-go-v2 go run . 2>&1)"; then
  record "AWS Go SDK v2" "PASS" "HTTP/HTTPS x path/vhost (default aws-chunked checksums)"
else
  echo "${out}" >&2
  record "AWS Go SDK v2" "FAIL" "See stderr output"
fi
if out="$(cd "${SCRIPT_DIR}/probes/go-probes" && CM_GO_PROBE=minio-go go run . 2>&1)"; then
  record "minio-go" "PASS" "HTTP/HTTPS x path/vhost (trailing slash, signed aws-chunked)"
else
  echo "${out}" >&2
  record "minio-go" "FAIL" "See stderr output"
fi

# 6. rclone
run_rclone_mode() {
  local label="$1" ep="$2" ca_flag="$3"
  local bucket="cm-rclone-${label}"
  local sample="${RUN_DIR}/rclone-${label}.txt"
  printf 'rclone payload %s\n' "${label}" >"${sample}"
  local conf="${RUN_DIR}/rclone-${label}.conf"
  cat >"${conf}" <<EOF
[fbs]
type = s3
provider = Other
access_key_id = ${CM_ACCESS_KEY}
secret_access_key = ${CM_SECRET_KEY}
region = us-east-1
endpoint = ${ep}
force_path_style = true
EOF
  if command -v rclone >/dev/null 2>&1; then
    rclone --config "${conf}" ${ca_flag} mkdir "fbs:${bucket}"
    rclone --config "${conf}" ${ca_flag} copyto "${sample}" "fbs:${bucket}/hello.txt"
    rclone --config "${conf}" ${ca_flag} ls "fbs:${bucket}" | grep -q "hello.txt"
    test "$(rclone --config "${conf}" ${ca_flag} cat "fbs:${bucket}/hello.txt")" = "$(cat "${sample}")"
    rclone --config "${conf}" ${ca_flag} purge "fbs:${bucket}"
  else
    docker run --rm --network host --entrypoint sh \
      -v "${RUN_DIR}:${RUN_DIR}" \
      rclone/rclone:latest -ec "
        rclone --config '${conf}' ${ca_flag} mkdir 'fbs:${bucket}'
        rclone --config '${conf}' ${ca_flag} copyto '${sample}' 'fbs:${bucket}/hello.txt'
        rclone --config '${conf}' ${ca_flag} ls 'fbs:${bucket}' | grep -q 'hello.txt'
        rclone --config '${conf}' ${ca_flag} purge 'fbs:${bucket}'
      "
  fi
}
if out="$(
  run_rclone_mode "http" "${CM_HTTP_ENDPOINT}" "" &&
  run_rclone_mode "https" "${CM_HTTPS_ENDPOINT}" "--ca-cert ${CM_CA_CERT}"
)" 2>&1; then
  record "rclone" "PASS" "HTTP/HTTPS (mkdir, copyto, ls, cat, purge)"
else
  echo "${out}" >&2
  record "rclone" "FAIL" "See stderr output"
fi

# 7. restic
run_restic_mode() {
  local label="$1" ep="$2" ca_flag="$3"
  local bucket="cm-restic-${label}"
  local src="${RUN_DIR}/restic-src-${label}"
  local dst="${RUN_DIR}/restic-dst-${label}"
  mkdir -p "${src}" "${dst}"
  printf 'restic backup content %s\n' "${label}" >"${src}/notes.txt"
  local repo="s3:${ep}/${bucket}"
  if command -v restic >/dev/null 2>&1; then
    AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" RESTIC_PASSWORD="matrix-password" \
      restic -r "${repo}" ${ca_flag} init >/dev/null
    AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" RESTIC_PASSWORD="matrix-password" \
      restic -r "${repo}" ${ca_flag} backup "${src}" >/dev/null
    AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" RESTIC_PASSWORD="matrix-password" \
      restic -r "${repo}" ${ca_flag} snapshots >/dev/null
    AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" RESTIC_PASSWORD="matrix-password" \
      restic -r "${repo}" ${ca_flag} restore latest --target "${dst}" >/dev/null
    AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" RESTIC_PASSWORD="matrix-password" \
      restic -r "${repo}" ${ca_flag} check >/dev/null
  else
    docker run --rm --network host --user "$(id -u):$(id -g)" --entrypoint sh \
      -v "${RUN_DIR}:${RUN_DIR}" \
      -e HOME="${RUN_DIR}" \
      -e AWS_ACCESS_KEY_ID="${CM_ACCESS_KEY}" \
      -e AWS_SECRET_ACCESS_KEY="${CM_SECRET_KEY}" \
      -e RESTIC_PASSWORD="matrix-password" \
      restic/restic:latest -ec "
        restic -r '${repo}' ${ca_flag} init >/dev/null
        restic -r '${repo}' ${ca_flag} backup '${src}' >/dev/null
        restic -r '${repo}' ${ca_flag} snapshots >/dev/null
        restic -r '${repo}' ${ca_flag} restore latest --target '${dst}' >/dev/null
        restic -r '${repo}' ${ca_flag} check >/dev/null
      "
  fi
}
if out="$(
  run_restic_mode "http" "${CM_HTTP_ENDPOINT}" "" &&
  run_restic_mode "https" "${CM_HTTPS_ENDPOINT}" "--cacert ${CM_CA_CERT}"
)" 2>&1; then
  record "restic" "PASS" "HTTP/HTTPS (init, backup, snapshots, restore, check)"
else
  echo "${out}" >&2
  record "restic" "FAIL" "See stderr output"
fi

echo ""
if [[ "${FAILURES}" -gt 0 ]]; then
  echo "Client matrix finished with ${FAILURES} failure(s)." >&2
  exit 1
fi
echo "All 7 clients passed."
