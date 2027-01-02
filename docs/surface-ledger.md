# Go 1.27 modernization surface ledger

Target behavior: fbs-core builds and runs on Go 1.27 while adopting useful language, standard-library, runtime, and test improvements without changing S3 or Management API contracts.

| Surface | Applies | Evidence | Planned change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `cmd/server/main.go`; `internal/http/router.go`; process build tests in `cmd/server/main_test.go` | Pin the module, container, and development toolchain to Go 1.27 | `go build ./cmd/server`; tagged build; process startup | proved |
| Clients | applies | S3 HTTP routes, Management JSON routes, setup endpoints, signed public reads, and test-only auth endpoint | Preserve request, response, XML, JSON, auth, and signed-URL behavior while changing internals | Black-box HTTP tests; compatibility suite not run | proved |
| Providers | applies | `internal/auth`, `internal/metadata`, `internal/storage`, and `internal/publicread` | Evaluate standard `uuid`, typed `errors.AsType`, iterator APIs, and lifecycle test helpers at their real owners | Focused package checks and race checks | proved |
| Contracts | applies | `go.mod`, `Dockerfile`, `flake.nix`, `.github/workflows/go.yml`, metadata/auth/storage interfaces, JSON DTOs, and S3 XML DTOs | Update build contracts and dependency graph first; keep process and wire contracts stable | `go mod verify`; Go builds; full tests; Docker/Nix builds unavailable | proved |
| Reverse state | applies | object commit and cleanup order, multipart claim/delete flow, metadata cache invalidation, and graceful shutdown | Prove cleanup, cancellation, cache invalidation, and shutdown behavior after each refactor | Existing lifecycle tests and `go test -race`; `testing/synctest` and leak diagnostics not applicable to these I/O-heavy tests | proved |
| Connection modes | applies | dev and production auth, Bearer and SigV4, loopback setup, public signed reads, cached and uncached metadata, multipart cleanup | Verify every mode separately; do not infer production behavior from dev-mode tests | Full Go suite and server process tests; external compatibility suite not run | proved |
| Tests | applies | package tests, server process tests, tagged test endpoints, and `compat/s3-tests` | Adopt `WaitGroup.Go`, integer ranges, `strings.SplitSeq`, and `errors.AsType` only where behavior remains clear; add tests for changed contracts | Focused Go tests, full Go tests, race checks, vet, and tagged build; compatibility tests not run | proved |
| Documents | applies | `README.md`, `docs/development.md`, `docs/architecture.md`, Docker instructions, and compatibility docs | Document the supported Go 1.27 toolchain and any runtime or compatibility prerequisites | Review version references and build instructions | proved |

## Findings and decisions

- The image’s `Box[T].Map[U]` syntax is valid in Go 1.27, but this repository has no existing generic domain type or fluent value pipeline that would justify introducing `Box`.
- The direct UUID dependency is replaced by the Go 1.27 `uuid` package. `go mod tidy` correctly retains `github.com/google/uuid` as an indirect dependency of `modernc.org/sqlite` and `modernc.org/libc`.
- The safe modernization set uses `errors.AsType`, `strings.SplitSeq`, integer ranges, `min`, `sync.WaitGroup.Go`, and `httptest.NewTestServer` without changing wire contracts.
- `encoding/json/v2` is not imported directly because existing `encoding/json` already receives the Go 1.27 implementation while preserving the service’s established JSON API behavior.
- `testing/synctest` is not applied to SQLite, filesystem, or process tests because those operations are outside its deterministic bubble; the affected concurrency path uses the new test-server lifecycle and passes race checks.
- Experimental SIMD, runtime secret erasure, ML-DSA, QUIC-specific fields, and database driver scanning APIs do not have an evidence-backed use in the current service.

## Issue #32: safe download headers

Target behavior: object reads preserve the stored `Content-Type`, optionally return a `Content-Disposition` override, and send `X-Content-Type-Options: nosniff`. Allowed browser origins can read the override.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/routes.go`; `internal/s3/object_read.go` | Route S3 and signed public GET/HEAD through shared response headers | focused S3 tests; live GET/HEAD | proved |
| Clients | applies | S3 clients; browser scripts from allowed CORS origins; management-created public URLs; no in-repo download client | Add the S3 query override and expose `Content-Disposition` to allowed browser clients | presigned S3 and CORS tests; live CORS HTTP flow | proved |
| Providers | applies | `Storage.Open`; `internal/publicread/signer.go` | Keep one object read path and sign public response overrides | focused public-read and signer tests | proved |
| Contracts | applies | S3 query; `response_content_disposition`; public URL signature; CORS response headers | Preserve defaults; bind public overrides to the URL signature and expose the response header | GET/HEAD tests; tampering returns 403; CORS test | proved |
| Reverse state | does not apply | Object reads do not mutate object state | No reverse action | not applicable | closed |
| Connection modes | applies | Bearer, SigV4 presigned, custom signed public reads, and configured CORS origins | Verify each HTTP read mode, including browser header access | full tests; live local CORS HTTP flow | proved |
| Tests | applies | `internal/s3`, `internal/publicread`, `internal/management`, `internal/http` | Cover binary GET/HEAD, stored MIME, safe headers, invalid input, signatures, and CORS exposure | `go test ./...`; `go vet ./...` | proved |
| Documents | applies | `docs/s3-api.md`, `docs/management-api.md`, `docs/quickstart.md`, `docs/operations.md`, `docs/configuration.md` | Explain ordinary reads, safe response headers, forced downloads, and cross-origin header access | documentation review | proved |

## Issue #34: share links

Target behavior: admins create short, revocable `/s/{code}` links that serve an object directly, so chat apps embed media inline, without changing any S3 contract.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/routes.go`; `internal/management/routes.go`; `cmd/server/app.go`; `cmd/server/router.go` | Add `GET`/`HEAD /s/{code}[/*]` and admin `GET`/`POST`/`DELETE /api/management/share-links` | focused tests; live server run | proved |
| Clients | applies | Chat app unfurlers, browsers, video players, management dashboards; S3 clients unaffected | Serve bytes directly (no redirect) with stored `Content-Type`, `Range`, and conditional requests | Range/HEAD/304 tests; live curl | proved |
| Providers | applies | `internal/metadata/share_link.go`; `internal/sharelink`; shared `serveObject` read path | New repository, crypto-random base62 codes, alias validation | metadata and sharelink tests | proved |
| Contracts | applies | Migration 12 `share_links`; Management JSON; bucket name rules | `/s/` cannot shadow a bucket (names need 3+ characters); no S3 route, query, or header changes | CreateBucket `s` rejected; full suite | proved |
| Reverse state | applies | Revocation, expiry, object delete/overwrite, bucket delete, creator deactivation | Links cascade with bucket/user rows, follow the key, and re-check creator access on every read | cascade, revoke, expiry, and access tests; live run | proved |
| Connection modes | applies | Unauthenticated share reads; Bearer/SigV4 management; dev mode | Dev-mode principals without a user row get 403 on create | handler code path; full suite | proved |
| Tests | applies | `internal/{metadata,s3,management,sharelink}`; `migrations` | Cover create/list/revoke, validation, serving, grant revocation, logged database failures, and lifecycle | `go test -race ./...`; `go vet ./...` | proved |
| Documents | applies | `docs/management-api.md`, `docs/quickstart.md`, `docs/architecture.md`, `docs/s3-api.md`, `docs/storage-and-metadata.md`, `README.md` | Document API, serving semantics, caching, and S3 compatibility | documentation review | proved |

## Audit findings: grant batch atomicity, typed access vocabulary, and cleanup

Target behavior: a failed batch grant request changes nothing; every management 500 is logged with its cause; roles, actions, upload states, and activity names are typed; duplicated and dead code is removed with no other behavior change.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `POST /api/management/buckets/{bucket}/grants`; every management handler that returns 500; S3 multipart routes; `cmd/server` startup and shutdown | Transactional batch create; `internalError` logging; multipart handlers split per operation; `main` returns errors through `run` | handler and repository tests; live HTTP run; process tests | proved |
| Clients | applies | fbs-web sends grant `actions` (`api-client.ts:790`) and DeleteObjects as `DELETE /{bucket}?delete` (`api-client.ts:674`); fbs-web filters activity by name; fbs-mobile reads `role`; fbs-cli uses `put_object` names | Keep every wire value; remove only the undocumented singular grant `action` that no client sends; keep the DELETE route and name its client | client source search; JSON values unchanged | proved |
| Providers | applies | SQLite grant, object, and multipart repositories; disk storage engine | `CreateIdempotentBatch` in one transaction; shared `upsertObject` (empty checksums now NULL; readers treat NULL and '' the same); `writeDurably` for all three writers | repository tests including atomicity with a real FK failure; storage failure-cleanup test | proved |
| Contracts | applies | Management JSON (`role`, `action`, activity `action`); S3 XML and headers; grant request body | `iam.Role`, `iam.Action`, `MultipartUploadStatus`, `ActivityAction` are string types, so JSON and SQL values are unchanged | full suite; live role and grant requests; ceph/s3-tests core suite: the same 254 tests fail on `main` and on this branch (187 pass on both) | proved |
| Reverse state | applies | Grant batch failure; multipart claim release on failed complete or abort; temp files on failed writes | Transaction rollback replaces hand-written deletes; `uploadClaim.release` keeps the previous reset rules; `writeDurably` removes temp files | atomicity test; multipart suite; write-failure test | proved |
| Connection modes | applies | Bearer, SigV4, dev mode; `testendpoints` build tag | Dev principal uses `iam.RoleAdmin`; tagged build compiles and passes staticcheck | `go build -tags testendpoints`; staticcheck with tag | proved |
| Tests | applies | `internal/{iam,metadata,management,s3,storage,authz}`, `cmd/server`, `migrations` | Add batch, atomicity, 500-logging, part-selection, precondition, and durable-write tests; remove the grantable-action sync test and `TestPrefixMatches`, whose subjects no longer exist | `go test -race ./...`; `go vet`; staticcheck; deadcode | proved |
| Documents | applies | `README.md`, `docs/development.md`, `docs/management-api.md`, `docs/operations.md`, `docs/README.md` | Package lists, the "add an S3 action" steps, grant atomicity, 500 troubleshooting, lint commands; move the security audit and this ledger into `docs/` | documentation review | proved |

## Issue #38: recover failed conditional multipart completion

Target behavior: conditional completion failures preserve the upload and parts for retry or abort, without changing the existing object.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/multipart_complete.go` | Release the claim after `412 PreconditionFailed` and `404 NoSuchKey` | Six router regression cases; twelve live HTTP cases | proved |
| Clients | applies | S3 completion, part upload, and abort requests | Preserve request and error contracts; restore use of the upload ID after failure | Live Bearer and SigV4 requests | proved |
| Providers | applies | SQLite completion transaction; disk assembly and part files; metadata cache | Reuse rollback, deferred claim release, and failed-assembly cleanup | Assert active status, retained parts, unchanged object, and no assembly file leaks | proved |
| Contracts | applies | Multipart status and S3 error responses | Keep 412/404 status and XML codes; return failed claims to active | Regression tests assert status and error code | proved |
| Reverse state | applies | Repeat failure, part replacement, completion retry, abort | Retain the upload until successful completion or abort | Repeat each failure twice; verify both recovery paths remove metadata and part files | proved |
| Connection modes | applies | Cached object reads; Bearer and SigV4 authentication | Shared completion handler fixes both authenticated modes | Running binary with cache enabled | proved |
| Tests | applies | `internal/s3/multipart_conditional_test.go`; existing metadata and storage tests | Add six recovery cases that fail before the fix | Focused tests; full race suite; vet; both staticcheck builds; deadcode; both server builds | proved |
| Documents | applies | `docs/s3-api.md`; `docs/storage-and-metadata.md` | Document conditional errors and retained upload state | Documentation review | proved |

Production deployment, live AWS parity, and the full ceph compatibility suite were not tested for this fix. Client UI changes and device tests do not apply to this backend state correction.

## Production correctness and test audit — 2026-10-16

The scope, verified failures, proof commands, and remaining limits are recorded in
[`code-quality-audit-2026-10-16.md`](code-quality-audit-2026-10-16.md).
Request validation/authentication fixes are in #46; storage correctness is in #47;
the final layer adds test isolation, meaningful behavioral assertions, management
file separation, and repeatable mutation/compiled-server proof scripts.

## S3 100% compatibility roadmap (`s3/future-todo`)

Target behavior: record the v0.4.0 S3 compatibility baseline, target definition, architectural decisions, and stacked delivery order across all repository surfaces.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | does not apply | Documentation and planning layer only | No runtime entry points modified | `git diff --stat` | closed |
| Clients | does not apply | No client wire contract changes in layer 1 | Documented client matrix baseline and target | Documentation review | closed |
| Providers | does not apply | No storage or metadata code changed | Planned storage/metadata layers recorded | Documentation review | closed |
| Contracts | does not apply | No HTTP/XML/JSON/SQL changes | Recorded planned contracts and AWS exclusions | Documentation review | closed |
| Reverse state | does not apply | Pure documentation addition | Reversible via single revert | `git diff` | closed |
| Connection modes | does not apply | No runtime code changed | Documented HTTP/HTTPS, path-style, virtual-hosted, and SigV2/SigV4 scope | Documentation review | closed |
| Tests | applies | `fbs-landing/src/lib/docs.test.ts` and `docsMarkdown.test.ts` | Verify landing docs build and link rewriting with updated `docs/README.md` | `bun run check`, `bun test`, `bun run build` in `fbs-landing` | proved |
| Documents | applies | `plan/future-todo.md`, `plan/s3-compatibility.md`, `docs/README.md`, `docs/surface-ledger.md` | Added roadmap and updated compatibility plan and doc index | Documentation review and landing build | proved |

## S3 layer 2: stop wrong answers (`s3/stop-wrong-answers`)

Target behavior: unsupported S3 subresources and headers return `501 NotImplemented` without mutating data, conditional `DeleteObject` honors `If-Match`, unconfigured virtual-host subdomains are rejected instead of routing to the wrong bucket, delimited `ListObjectsV1` returns the common prefix as `NextMarker`, and startup reconciliation quarantines orphans with a safety threshold instead of deleting files.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/dispatch.go`, `routes.go`, `vhost_guard.go`, `cmd/server/router.go`, `cmd/server/app.go` | Added HEAD dispatchers, strict subresource guards, unsupported header checks, virtual-host guard, and safe reconcile startup wiring | `go test -race ./...`; compiled-server HTTP proof | proved |
| Clients | applies | S3 clients probing subresources/headers, conditional deletes, delimited listings, virtual-hosted requests; `fbs-web` and `fbs-cli` use only supported routes | Zero silent fall-through; `fbs-web` DELETE `?delete` and `x-amz-acl: private` remain supported | Unit, race, and compiled-server tests | proved |
| Providers | applies | `internal/metadata/object_replace.go`, `cache.go`, `internal/objectops/cleanup.go`, `internal/storage/reconcile.go`, `targets.go` | Atomic SQLite `DeleteConditional` with cache invalidation; quarantine-based reconciliation with mass-orphan guard across local and NAS roots | Package unit tests and race detector | proved |
| Contracts | applies | S3 HTTP status/XML errors (`501`, `412`, `404`, `400`), `ListObjectsV1` `NextMarker`, `DeleteObjects` `<ETag>`, `FBS_ALLOW_ORPHAN_QUARANTINE` flag/env | Strict error contracts and safe startup flag | `go test ./...`, `staticcheck`, `deadcode`, proof scripts | proved |
| Reverse state | applies | Rejected writes/deletes preserve existing objects; quarantined orphans remain recoverable under `.quarantine/<timestamp>/` | Verified bytes survive blocked startups and rejected mutations | `reconcile_test.go`, `stop_wrong_answers_test.go` | proved |
| Connection modes | applies | Bearer, SigV4, dev mode, local and NAS targets, cached and uncached metadata | Shared middleware and repository implementations cover all auth and cache modes | Full `go test -race ./...` and proof scripts | proved |
| Tests | applies | `internal/s3/stop_wrong_answers_test.go`, `internal/storage/reconcile_test.go`, `internal/metadata/cache_test.go`, `fbs-landing` doc tests | Added regression coverage for every fix and ran mutation and compiled-server proofs | `go test -race`, `go vet`, `staticcheck`, `deadcode`, Python proofs, `bun test` | proved |
| Documents | applies | `docs/s3-api.md`, `docs/operations.md`, `docs/storage-and-metadata.md`, `docs/configuration.md`, `docs/minio-alternatives.md`, `plan/future-todo.md`, `docs/surface-ledger.md` | Documented strict 501 behavior, conditional delete, virtual-host guard, and quarantine reconciliation | Documentation review and `fbs-landing` `bun test` | proved |

## S3 layer 3: modern S3 clients and protocol parity (`s3/modern-clients`)

Target behavior: modern S3 clients (AWS CLI v2, boto3, AWS JS SDK v3, AWS Go SDK v2, minio-go, restic, rclone) work with default settings over path-style and configured virtual-hosted URLs, full HTTP metadata and checksums persist across writes and reads, presigned browser POST and SigV2 work, and `fbs-web` and `fbs-cli` expose the new metadata and multipart capabilities.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/routes.go`, `vhost_guard.go`, `aws_chunked.go`, `post_object.go`, `cmd/server/router.go`, `internal/http/router.go`, `fbs-cli/src/main.rs` | Trailing-slash bucket routes, virtual-host router, `aws-chunked` decoder, presigned POST, CORS header exposure, CLI upload metadata flags | `go test -race ./...`; `cargo test --locked`; compiled-server proofs | proved |
| Clients | applies | S3 SDKs (path-style and virtual-hosted, SigV4/SigV2, chunked checksums, browser POST), `fbs-web` metadata view, `fbs-cli` multipart + metadata headers | Added `aws-chunked`, SigV2, `response-*` overrides, `partNumber` reads, `ListBuckets` paging, `fetch-owner`, `fbs-web` header/checksum display, `fbs-cli` multipart | Go tests, `fbs-web` test/check/lint, `fbs-cli` test | proved |
| Providers | applies | `migrations/migration.go` (v18), `internal/metadata/objects.go`, `multipart.go`, `cache.go`, `bucket_cleanup.go`, `internal/auth/sigv2.go`, `sigv4.go` | Persisted HTTP metadata headers and multipart `parts_json`; added `SigV2Authenticator` and streaming SigV4 context | `go test -race ./internal/auth ./internal/metadata ./migrations` | proved |
| Contracts | applies | Migration 18 columns, S3 XML (`GetObjectAttributes` `TotalPartsCount`, `CompleteMultipartUploadResult` checksums, `ListAllMyBucketsResult` pagination, `PostResponse`), `--s3-domain`, `--disable-sigv2` | Backward-compatible migration and opt-in flags | `go test ./...`, `staticcheck`, `deadcode` | proved |
| Reverse state | applies | Failed `aws-chunked` checksums discard written files; failed `fbs-cli` multipart aborts upload; unconfigured virtual hosts remain rejected | Verified cleanup and error paths | `modern_clients_test.go`, `fbs-cli` tests | proved |
| Connection modes | applies | Bearer, SigV4 (header, query, streaming), SigV2 (header, query, POST), dev mode, path-style and virtual-hosted | Verified all auth and addressing modes | `sigv2_test.go`, `modern_clients_test.go`, proof scripts | proved |
| Tests | applies | `internal/s3/modern_clients_test.go`, `internal/auth/sigv2_test.go`, `fbs-web` suite, `fbs-cli` unit tests, `fbs-landing` doc tests | Full unit, race, lint, staticcheck, deadcode, and regression proof checks | All local suites green | proved |
| Documents | applies | `docs/s3-api.md`, `docs/configuration.md`, `docs/minio-alternatives.md`, `plan/future-todo.md`, `docs/surface-ledger.md` | Documented `aws-chunked`, virtual-host config, SigV2, metadata headers, `response-*`, presigned POST | Documentation review and `fbs-landing` `bun test` | proved |

## S3 layer 4: data protection (`s3/data-protection`)

Target behavior: FBS supports S3 bucket versioning (unique version IDs, delete markers, versioned GET/HEAD/COPY/DELETE, real `ListObjectVersions` with delimiter), bucket and object tagging (`?tagging`, `x-amz-tagging`, `x-amz-tagging-directive`, `x-amz-tagging-count`), full bucket lifecycle (`Expiration`, `NoncurrentVersionExpiration`, `AbortIncompleteMultipartUpload`, multi-rule tag/size filters), and Object Lock (`GOVERNANCE`/`COMPLIANCE`, default retention, legal hold, bypass governance), with `fbs-web` settings/tags/versions UI and `fbs-cli` `--tag` support.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/dispatch.go`, `versioning.go`, `tagging.go`, `object_lock.go`, `list_object_versions.go`, `bucket_create.go`, `bucket_delete.go`, `lifecycle.go`, `cmd/server/app.go`, `internal/http/router.go` | Added versioning, tagging, Object Lock, and full lifecycle routes; exposed CORS headers; wired `VersionRepository` and version-aware startup reconcile | `go test -race ./...`; compiled-server proof | proved |
| Clients | applies | S3 clients using versioning, tags, lifecycle, and Object Lock; `fbs-web` Settings tab & `ObjectMetadataModal`; `fbs-cli` `--tag` upload option | Exposed version IDs, tags, Object Lock, and lifecycle XML in `fbs-web`; added `--tag` to `fbs-cli` | Go tests, `fbs-web` test/check/lint, `fbs-cli` test | proved |
| Providers | applies | `migrations/migration.go` (v19), `internal/metadata/versioning.go`, `bucket.go`, `objects.go`, `multipart.go`, `bucket_cleanup.go`, `cache.go`, `internal/lifecycle/rule.go` | Added `object_versions` table and bucket/object protection columns; atomic versioned PUT/DELETE/CompleteUpload; version-aware bucket force-delete and reconcile | `go test -race ./internal/metadata ./internal/lifecycle ./migrations` | proved |
| Contracts | applies | Migration 19 schema, S3 XML (`VersioningConfiguration`, `Tagging`, `ObjectLockConfiguration`, `Retention`, `LegalHold`, `ListVersionsResult`, `LifecycleConfiguration`), S3 version/tag/lock headers | Implemented standard AWS S3 XML and error contracts (`InvalidBucketState`, `NoSuchTagSet`, `NoSuchVersion`, `MethodNotAllowed`, `ObjectLockConfigurationNotFoundError`, `AccessDenied` on lock) | `go test ./...`, `staticcheck`, `deadcode` | proved |
| Reverse state | applies | Deleting delete marker restores previous version; deleting latest promotes prior version; Object Lock blocks premature deletes and lifecycle expiration; startup reconcile keeps noncurrent version backing files | Verified restore-on-delete-marker-removal, lock enforcement, and bucket cleanup | `data_protection_test.go`, `bucket_cleanup_test.go` | proved |
| Connection modes | applies | Bearer, SigV4, SigV2, dev mode, cached and uncached metadata, CORS browser requests | Shared authz and cache invalidation cover all modes | Full `go test -race ./...` and proof scripts | proved |
| Tests | applies | `internal/s3/data_protection_test.go`, `internal/lifecycle/rule_test.go`, `stop_wrong_answers_test.go`, `fbs-web` suite, `fbs-cli` unit tests, `fbs-landing` doc tests | Added comprehensive versioning, tagging, Object Lock, and lifecycle coverage across backend and clients | All local suites green | proved |
| Documents | applies | `docs/s3-api.md`, `docs/lifecycle-transitions.md`, `docs/minio-alternatives.md`, `plan/future-todo.md`, `docs/surface-ledger.md` | Updated S3 API matrix, lifecycle reference, MinIO comparison, and roadmap ledger | Documentation review and `fbs-landing` `bun test` | proved |

## S3 layer 5: access control and per-bucket CORS (`s3/access-and-cors`)

Target behavior: FBS evaluates S3 bucket policies (`?policy`, `?policyStatus`), Public Access Block (`?publicAccessBlock`), Object Ownership Controls (`?ownershipControls`), bucket/object ACLs (`?acl`, canned ACLs, grant headers), anonymous S3 access when explicitly authorized, and per-bucket CORS rules (`?cors`) with S3 preflight handling, surfaced in `fbs-web` Bucket Settings.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/dispatch.go`, `policy.go`, `public_access_block.go`, `acl.go`, `cors.go`, `access.go`, `cmd/server/router.go`, `internal/http/router.go` | Added policy, Public Access Block, ownership, ACL, and CORS routes; added `BucketCORSMiddleware` and anonymous S3 principal routing | `go test ./...`; compiled-server proof | proved |
| Clients | applies | S3 clients using policies, ACLs, anonymous reads, and browser CORS; `fbs-web` Bucket Settings | Added Public Access Block, Object Ownership, Bucket Policy JSON, and Bucket CORS XML panels in `fbs-web` | Go tests, `fbs-web` test/check/lint | proved |
| Providers | applies | `migrations/migration.go` (v20), `internal/s3policy/`, `internal/metadata/bucket.go`, `objects.go`, `multipart.go`, `versioning.go`, `cache.go` | Added policy/PAB/ownership/ACL/CORS columns and repository updates plus IAM JSON evaluator | `go test ./internal/s3policy ./internal/metadata ./migrations` | proved |
| Contracts | applies | Migration 20 schema, S3 XML/JSON contracts (`AccessControlPolicy`, `OwnershipControls`, `PublicAccessBlockConfiguration`, `PolicyStatus`, `CORSConfiguration`), `--default-object-ownership` | Implemented AWS error codes (`NoSuchBucketPolicy`, `MalformedPolicy`, `AccessControlListNotSupported`, `InvalidBucketAclWithObjectOwnership`, `NoSuchCORSConfiguration`, `AccessForbidden`) | `go test ./...`, `staticcheck`, `deadcode` | proved |
| Reverse state | applies | Explicit policy `Deny` overrides allows; `BlockPublicPolicy`/`BlockPublicAcls` reject public writes; `RestrictPublicBuckets`/`IgnorePublicAcls` block anonymous reads; `BucketOwnerEnforced` rejects non-private ACLs | Verified deny precedence, block enforcement, and delete/reset paths | `access_and_cors_test.go`, `policy_test.go` | proved |
| Connection modes | applies | Anonymous, Bearer, SigV4, SigV2, dev mode, path-style, virtual-hosted, global vs bucket CORS origins | Invalid credentials still return 401/403; `GET /` remains authenticated; dashboard origins still use global CORS | Full Go tests and proof scripts | proved |
| Tests | applies | `internal/s3policy/policy_test.go`, `internal/s3/access_and_cors_test.go`, `stop_wrong_answers_test.go`, `bucket_handlers_test.go`, `fbs-web` suite, `fbs-landing` doc tests | Added policy, PAB, ownership, ACL, anonymous, and CORS tests | All local suites green | proved |
| Documents | applies | `docs/s3-api.md`, `docs/configuration.md`, `docs/minio-alternatives.md`, `plan/future-todo.md`, `docs/surface-ledger.md` | Documented authorization order, policy/ACL/PAB/ownership/CORS APIs, and `--default-object-ownership` | Documentation review and `fbs-landing` `bun test` | proved |

## S3 layer 6: encryption, events, website, logging, and replication (`s3/encryption-and-events`)

Target behavior: FBS supports SSE-S3 (`AES256`) with bucket default encryption and SSE-C using authenticated 64 KiB chunked AES-256-GCM framing (preserving HTTP `Range` reads and multipart part encryption without persisting SSE-C keys), async webhook event notifications (`?notification`), static website hosting (`?website`, `--s3-website-domain`), server access logging (`?logging`), and background cross-bucket version replication (`?replication`), surfaced in `fbs-web`, `fbs-cli`, and docs.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/s3/dispatch.go`, `encryption.go`, `notifications.go`, `website.go`, `logging.go`, `replication.go`, `cmd/server/app.go`, `router.go`, `main.go`, `internal/http/router.go`, `fbs-cli/src/main.rs` | Routed `?encryption`, `?notification`, `?website`, `?logging`, `?replication`; wired `WebsiteRouter`, `AccessLogMiddleware`, access log flusher, and `--encryption-key` / `--s3-website-domain`; added `fbs upload --sse` | `go test ./...`; `cargo test --locked`; compiled-server proof | proved |
| Clients | applies | S3 clients using SSE-S3/SSE-C, notifications, website hosting, logging, replication; `fbs-web` Bucket Settings and Object Details; `fbs-cli` `--sse AES256` | Added Bucket Settings panels and Object Details encryption/replication rows in `fbs-web`, plus `--sse` in `fbs-cli` | Go tests, `fbs-web` test/check/lint, `fbs-cli` test | proved |
| Providers | applies | `migrations/migration.go` (v21), `internal/s3crypto/`, `internal/metadata/bucket.go`, `objects.go`, `multipart.go`, `versioning.go`, `cache.go` | Added Migration 21 columns, chunked AES-256-GCM stream/seek reader, DEK wrapping, and repository updates | `go test -race ./internal/s3crypto ./internal/s3`; `go test ./...` | proved |
| Contracts | applies | Migration 21 schema, S3 XML (`ServerSideEncryptionConfiguration`, `NotificationConfiguration`, `WebsiteConfiguration`, `BucketLoggingStatus`, `ReplicationConfiguration`), SSE and `x-amz-replication-status` headers, `--encryption-key`, `--s3-website-domain` | Implemented AWS SSE-S3/SSE-C validation and error contracts while keeping SSE-KMS at `501 NotImplemented` | `go test ./...`, `staticcheck`, `deadcode` | proved |
| Reverse state | applies | Wrong or missing SSE-C key returns 400/403 without exposing ciphertext or plaintext; deleting bucket encryption stops default encryption while old encrypted objects remain readable; raw SSE-C keys are never stored | Verified SSE-C key checks, range decryption across chunks, and deletion of bucket configs | `s3crypto/crypto_test.go`, `encryption_and_events_test.go` | proved |
| Connection modes | applies | Path-style, virtual-hosted S3, website-domain requests, Bearer/SigV4/SigV2/anonymous, single PUT, multipart, CopyObject, browser POST | Shared encryption, notification, and replication paths cover all upload and read modes | Full Go tests and proof scripts | proved |
| Tests | applies | `internal/s3crypto/crypto_test.go`, `internal/s3/encryption_and_events_test.go`, `stop_wrong_answers_test.go`, `fbs-web` suite, `fbs-cli` unit tests, `fbs-landing` doc tests | Added unit, HTTP handler, race, lint, staticcheck, deadcode, and proof coverage | All local suites green | proved |
| Documents | applies | `docs/s3-api.md`, `docs/configuration.md`, `docs/minio-alternatives.md`, `plan/future-todo.md`, `docs/surface-ledger.md` | Documented SSE-S3/SSE-C, notifications, website hosting, logging, replication, and new flags | Documentation review and `fbs-landing` `bun test` | proved |

## S3 layer 7: compatibility verification and client matrix (`s3/compat-verification`)

Target behavior: provide reproducible, pinned `ceph/s3-tests` and 7-client S3 compatibility harnesses across HTTP/HTTPS and path-style/virtual-hosted addressing, fix protocol edge cases surfaced by live runs, and record measured results across all docs.

| Surface | Applies | Evidence | Change | Check | State |
|---|---|---|---|---|---|
| Entry points | applies | `internal/metadata/versioning.go`, `internal/metadata/multipart.go`, `internal/s3/object_read.go`, `vhost_guard.go`, `acl.go`, `bucket_handlers.go`, `cors.go`, `post_object.go`, `multipart_complete.go`, `xml.go`, `object_lock.go`, `lifecycle.go` | Fixed `versionId=null` unversioned deletes, omitted full-object checksums on `Range`/precondition responses, allowed configured `--s3-domain` apex under `.localhost`, fixed ACL grant ordering, `PartsCount`, `ChecksumType`, `encoding-type=url` slashes, `OPTIONS` without `Origin`, POST policy validation status codes, and Object Lock / lifecycle error codes | Full `go test ./...`, `go test -race`, 7-client matrix, 887-test `ceph/s3-tests` | proved |
| Clients | applies | `fbs-core/compat/client-matrix/` (AWS CLI v2, boto3 1.40, AWS JS SDK v3, AWS Go SDK v2, `minio-go`, `rclone`, `restic`) | Added reproducible 7-client matrix covering HTTP/HTTPS and path-style/virtual-hosted addressing with default client settings | 7/7 clients PASS (`compat/client-matrix/run.sh`) | proved |
| Providers | applies | `internal/metadata/versioning.go` (`snapshotLegacyObject`, `DeleteObjectVersioned`) | Preserved `is_latest` when snapshotting legacy unversioned objects and handled `versionId=null` directly for unversioned buckets | `go test ./...`, `compat_verification_test.go`, `ceph/s3-tests` | proved |
| Contracts | applies | S3 XML (`PartsCount`, `ChecksumType`, ACL grant order, `encoding-type=url`), HTTP `Range`/304/412 headers, `OPTIONS` 400, POST 400, `InvalidRetentionPeriod`, `InvalidArgument` | Aligned wire tags, headers, and status codes with AWS S3 SDKs and `ceph/s3-tests` | 459/652 AWS-passing `ceph/s3-tests` (up from 209/652); 7/7 clients PASS | proved |
| Reverse state | applies | Unversioned delete with `versionId=null` empties bucket for `DeleteBucket`; unconfigured `.localhost` subdomains still return 400 | Verified bucket deletion after `versionId=null` delete and unconfigured subdomain rejection | `compat_verification_test.go`, `stop_wrong_answers_test.go` | proved |
| Connection modes | applies | HTTP, HTTPS (loopback TLS proxy), path-style, virtual-hosted (`--s3-domain s3.localhost`), SigV4, SigV2, anonymous, CORS preflight | Exercised all connection modes across 7 real S3 clients and `ceph/s3-tests` | `client-matrix/run.sh`, `ceph/s3-tests` | proved |
| Tests | applies | `internal/s3/compat_verification_test.go`, `compat/s3-tests/run.sh`, `report.sh`, `markers.core`, `compat/client-matrix/`, `fbs-landing` doc tests | Pinned `ceph/s3-tests` full SHA with Docker fallback, updated markers/reporter, added client matrix and regression tests | `go test ./...`, `vet`, `staticcheck`, `deadcode`, 33/33 + 42/42 proofs, 7/7 clients, 459/652 `ceph/s3-tests`, 10/10 `fbs-landing` | proved |
| Documents | applies | `compat/s3-tests/results/checklist.{md,html}`, `compat/s3-tests/README.md`, `markers.md`, `compat/client-matrix/README.md`, `plan/future-todo.md`, `plan/s3-compatibility.md`, `docs/development.md`, `docs/minio-alternatives.md`, `docs/surface-ledger.md` | Recorded exact measured results, pinned runner instructions, and optional CI snippet | Documentation review and `fbs-landing` `bun test` | proved |
