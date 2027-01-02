# Configuration

Configuration is loaded from environment variables and then overridden by command-line flags. Durations use Go duration strings such as `30s`, `15m`, or `24h`. Byte-size settings accept plain byte counts and parser-supported size strings.

## Defaults

| Setting | Default |
| --- | --- |
| HTTP address | `127.0.0.1:9000` |
| SQLite database | `./fbs.db` |
| Data directory | `./data` |
| Metadata cache | `536870912` bytes |
| S3 read `Cache-Control` | `private, max-age=0, must-revalidate` |
| Public read default TTL | `1h` |
| Public read maximum TTL | `24h` |
| HTTP read timeout | `15s` |
| HTTP write timeout | `30s` |
| HTTP idle timeout | `60s` |
| Shutdown timeout | `10s` |
| Multipart TTL | `24h` |
| Multipart cleanup interval | `1h` |
| CORS allowed origins | `http://localhost:3000`, `http://127.0.0.1:3000`, `http://localhost:5173`, `http://127.0.0.1:5173` |

## Environment Variables And Flags

| Environment variable | CLI flag | Description |
| --- | --- | --- |
| `FBS_HTTP_ADDR` | `--http-addr` | HTTP listen address. |
| `FBS_DB_PATH` | `--db-path` | SQLite database path or SQLite `file:` URI. |
| `FBS_DATA_DIR` | `--data-dir` | Object data root directory. |
| `FBS_DEV` | `--dev` | Enables local-only auth bypass. |
| `FBS_ALLOW_ORPHAN_QUARANTINE` | `--allow-orphan-quarantine` | Allows startup reconciliation to quarantine a large share of orphaned backing files instead of refusing to start. |
| `FBS_S3_DOMAIN` | `--s3-domain` | Comma-separated base domains for virtual-hosted S3 addressing (for example `fbs.example.com`). |
| `FBS_S3_WEBSITE_DOMAIN` | `--s3-website-domain` | Comma-separated base domains for static website hosting (for example `sites.example.com`, serving `{bucket}.sites.example.com`). |
| `FBS_ENCRYPTION_KEY` | `--encryption-key` | 32-byte master key (64 hex chars or base64) used to wrap SSE-S3 data encryption keys. Auto-generated and saved in `{data-dir}/.fbs-sse-master.key` when omitted. |
| `FBS_DISABLE_SIGV2` | `--disable-sigv2` | Disables AWS Signature Version 2 authentication when SigV4 and Bearer only are desired. |
| `FBS_DEFAULT_OBJECT_OWNERSHIP` | `--default-object-ownership` | Default Object Ownership Controls for new buckets (`BucketOwnerEnforced`, `BucketOwnerPreferred`, or `ObjectWriter`). Defaults to `BucketOwnerEnforced`. |
| `FBS_PUBLIC_BASE_URL` | `--public-base-url` | External base URL used in setup responses and signed public URLs. |
| `FBS_METADATA_CACHE_SIZE` | `--metadata-cache-size` | Metadata cache byte budget. Set `0` to disable repository cache wrappers. |
| `FBS_S3_CACHE_CONTROL` | `--s3-cache-control` | `Cache-Control` header for authenticated S3 reads. |
| `FBS_PUBLIC_READ_SIGNING_SECRET` | `--public-read-signing-secret` | Enables signed public reads. Must be at least 32 bytes. |
| `FBS_PUBLIC_READ_DEFAULT_TTL` | `--public-read-default-ttl` | Default TTL for generated public object URLs. |
| `FBS_PUBLIC_READ_MAX_TTL` | `--public-read-max-ttl` | Maximum TTL allowed when generating public object URLs. |
| `FBS_CORS_ALLOWED_ORIGINS` | `--cors-allowed-origins` | Comma-separated allowed browser origins. |
| `FBS_READ_TIMEOUT` | `--read-timeout` | HTTP server read timeout. |
| `FBS_WRITE_TIMEOUT` | `--write-timeout` | Total HTTP response write deadline; socket progress timeout for object downloads. See transfer timeout policy below. |
| `FBS_IDLE_TIMEOUT` | `--idle-timeout` | HTTP server idle timeout. |
| `FBS_SHUTDOWN_TIMEOUT` | `--shutdown-timeout` | Graceful shutdown timeout. |
| `FBS_MULTIPART_TTL` | `--multipart-ttl` | Age after which active multipart uploads become stale. |
| `FBS_MULTIPART_CLEANUP_INTERVAL` | `--multipart-cleanup-interval` | Background cleanup interval. Minimum `1m`. |

## Validation Rules

The server refuses to start when:

- HTTP address, database path, or data directory is empty.
- Metadata cache size is negative.
- `public-base-url` is not a valid request URI.
- Public read signing secret is set but shorter than 32 bytes.
- Public read TTLs are non-positive or default TTL exceeds max TTL.
- CORS origin list is empty.
- HTTP or shutdown timeouts are non-positive.
- Multipart TTL is non-positive.
- Multipart cleanup interval is below `1m`.
- Dev mode is enabled while binding to anything other than `127.0.0.1`, `localhost`, or `::1`.

## Storage Tiers And Archive

These settings are environment-only and optional:

| Environment variable | Purpose |
| --- | --- |
| `FBS_NAS_CONFIG` | Path to a JSON file mapping verified Linux NAS mounts to storage classes (for example `STANDARD_IA`). See [NAS Storage](./nas-storage.md). |
| `FBS_ARCHIVE_S3_BUCKET` | Dedicated AWS S3 bucket used for `GLACIER` lifecycle transitions and restores. Uses `AWS_REGION` and the standard AWS SDK credential chain. See [Archive Restores](./archive-restores.md). |

## Private Google Drive transfers

Create an FBS bucket and a dedicated private Google Drive folder. Enable the
Drive API for your OAuth app, grant the app access to the folder, and obtain
an [offline OAuth refresh token](https://developers.google.com/identity/protocols/oauth2/web-server#offline)
for an account that can create, read, and delete files there. Prefer the
[`drive.file` scope](https://developers.google.com/workspace/drive/api/guides/api-specific-auth)
with a folder created by or explicitly granted to the OAuth app. Supply the
credentials to the server through your deployment's secret configuration.

| Environment variable | Purpose |
| --- | --- |
| `FBS_GOOGLE_DRIVE_BUCKET` | Existing FBS bucket that uses Drive for new dashboard uploads. |
| `FBS_GOOGLE_DRIVE_FOLDER_ID` | Drive folder that owns the backing files. |
| `FBS_GOOGLE_DRIVE_CLIENT_ID` | Google OAuth client ID. |
| `FBS_GOOGLE_DRIVE_CLIENT_SECRET` | Google OAuth client secret. |
| `FBS_GOOGLE_DRIVE_REFRESH_TOKEN` | Offline access token refresh credential. |

These settings are environment-only. An authenticated server is required.
Keep token and folder settings available while indexed Drive files still exist.
Clear the bucket setting to stop new Drive uploads while retaining access to
existing Drive files. The dashboard sends media directly to Google and offers
**Download from Drive** on Drive-backed objects. Downloaders sign in with a
Google account that can access the file. A Google Drive error during an opted-in
upload is reported to the user, without sending the data to the FBS server.

Existing S3 clients upload through FBS as before. S3 reads, copies, and FBS share
links can stream a Drive-backed file through FBS using the configured account.
FBS-created Drive uploads skip any domain-wide default visibility; they still
inherit the configured folder’s permissions. They retain their initial binary revision so streamed reads
can stay on the revision verified against the object metadata.
The Drive bucket setting does not migrate existing files.


### Verify an enabled Drive deployment

Use a disposable FBS bucket, a private test Drive folder, and a non-sensitive
file larger than 16 MiB so the 8 MiB upload chunks span multiple requests.

1. Open the dashboard in a browser and inspect Network requests while uploading.
   The file bytes should appear only in PUT requests to Google; FBS should
   receive small start and completion requests. Do not export or share a
   network log containing bearer tokens or resumable session URLs.
2. Briefly interrupt network connectivity during a chunk, then restore it
   before the retries run out. The browser should check Google's acknowledged
   byte offset and resume using the same upload session. After completion,
   confirm there is one FBS object and one Drive backing file.
3. Choose **Download from Drive** while signed in to a Google account with
   access to the test folder, and compare the downloaded file's SHA-256 with
   the original. Repeat with an account without Drive access: Google should
   deny access even if FBS can show the download link.
4. Use your existing S3 client to read the same object, including a byte
   range, and open an FBS share link if sharing is enabled. These reads may
   stream through FBS by design. Compare the returned bytes with the original.
5. Delete the disposable object through FBS and verify it is gone from both
   stores. Clear the configured bucket and check that subsequent dashboard
   uploads use local storage, without removing credentials needed by any
   remaining Drive-backed objects.

The automated tests use simulated Drive responses. They do not establish that
a deployed Google account, folder, browser origin, or OAuth app is configured
correctly.

## Transfer Timeout Policy

`FBS_WRITE_TIMEOUT` defaults to `30s`. Ordinary responses retain the HTTP
server's total write deadline. Once an object has been authorized and opened,
the built-in HTTP server switches authenticated reads, signed public reads,
and share link reads to a socket progress timeout. This includes full GETs,
single ranges, and multipart range responses. Each socket write gets a fresh
deadline. If a write times out after sending some bytes, the server renews
the deadline and continues from the unsent bytes. If a timeout reports no
progress, the transfer ends and releases the handler. A partial write can
therefore take longer than the timeout without requiring a minimum rate for
completing a fixed-size chunk. Buffered progress can delay detection of a
stalled reader until a subsequent timeout reports no bytes sent.

Progress means bytes accepted by the server's socket, not bytes read by the
client application. TCP buffering and receive-window updates can pause
observable writes even while the client drains buffered data. Choose a timeout
longer than the expected network pauses; very small values can interrupt slow
clients. The default remains `30s`.

File transfers retain the standard library's optimized `ReadFrom`/`sendfile`
path where supported. Retried transfers preserve file offsets and range
limits, including when the operating system falls back to buffered copying.
HEAD and conditional responses retain `http.ServeContent` behavior. Requests
that fail authentication or object lookup retain the ordinary deadline. The
server resets the connection policy between requests, so keep-alive does not
carry a download's timeout behavior into later responses.

This policy is installed by the built-in HTTP/1 server's listener and request
connection context. Embedding the handlers in a different server does not
install it automatically. TLS and HTTP/2 termination at a reverse proxy is
independent of the backend connection's timeout policy.

`FBS_IDLE_TIMEOUT` controls idle keep-alive connections between requests; it
does not control an active download. Reverse proxies can impose their own
timeouts and buffering. Configure them to allow long transfers and preserve
range requests and object headers.

## CORS

CORS is configured globally with:

- Allowed methods: `GET`, `HEAD`, `POST`, `PATCH`, `PUT`, `DELETE`, `OPTIONS`.
- Allowed headers include `Authorization`, content headers, and common S3 SigV4 headers.
- Exposed headers: `ETag`, `x-amz-bucket-region`, and `Content-Disposition`.
- Credentials are allowed.
- Preflight max age is 300 seconds.


## Control Request Body Limits

Management and setup JSON requests accept at most 1 MiB and exactly one JSON
value, with trailing whitespace allowed within that limit. Bucket creation XML
is limited to 4 KiB. Multipart completion and multi-object deletion XML are
limited to 2 MiB. All three XML request types require exactly one root element
when a document is present. XML comments,
processing instructions, and whitespace outside that element are allowed; a
second element or trailing text is rejected before bucket/object mutations.
DOCTYPE directives are accepted only before the root, and rejected after it.
Bucket creation also permits an empty body.
Oversized control requests return HTTP 400 using their existing
JSON or S3 error format. These limits apply to known-length and chunked bodies.
Object and part upload streams retain their existing streaming behavior.
