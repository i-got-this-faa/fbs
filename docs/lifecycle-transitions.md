# Bucket Lifecycle Configuration

Bucket owners and admins can configure S3 lifecycle rules with `PUT /{bucket}?lifecycle`, inspect them with `GET /{bucket}?lifecycle`, and remove them with `DELETE /{bucket}?lifecycle`.

```sh
aws --endpoint-url "$FBS_ENDPOINT" s3api put-bucket-lifecycle-configuration --bucket logs --lifecycle-configuration '{"Rules":[{"ID":"cool-logs","Filter":{"Prefix":"logs/"},"Status":"Enabled","Transitions":[{"Days":30,"StorageClass":"STANDARD_IA"}],"Expiration":{"Days":90}}]}'
aws --endpoint-url "$FBS_ENDPOINT" s3api get-bucket-lifecycle-configuration --bucket logs
aws --endpoint-url "$FBS_ENDPOINT" s3api delete-bucket-lifecycle --bucket logs
```

## Supported Rule Features

- **Multiple rules:** up to 1000 enabled or disabled rules per bucket.
- **Filters:** legacy `<Prefix>`, `<Filter><Prefix>`, `<Filter><Tag>`, `<Filter><ObjectSizeGreaterThan>`, `<Filter><ObjectSizeLessThan>`, and `<Filter><And>` combining prefix, tags, and size thresholds.
- **Current object transitions:** `STANDARD_IA` (requires distinct `STANDARD` and `STANDARD_IA` targets, 128 KiB floor, 30 to 36500 days) and `GLACIER` (requires archive backend; see [Archive Restores](./archive-restores.md)).
- **Current object expiration:** `<Expiration><Days>`, `<Expiration><Date>`, and `<Expiration><ExpiredObjectDeleteMarker>true</ExpiredObjectDeleteMarker>`.
- **Noncurrent version cleanup:** `<NoncurrentVersionExpiration>` with `<NoncurrentDays>` and optional `<NewerNoncurrentVersions>`, plus `<NoncurrentVersionTransition>`.
- **Incomplete multipart cleanup:** `<AbortIncompleteMultipartUpload><DaysAfterInitiation>`.

## Execution Guarantees

At startup and hourly, the lifecycle worker evaluates every enabled rule in each configured bucket:

- Object Lock retention (`GOVERNANCE` or `COMPLIANCE`) and `ON` legal holds protect versions from lifecycle expiration without aborting the pass for other objects.
- Online `STANDARD_IA` transitions stage copies at unique paths, verify size and SHA-256, swap metadata only when the object generation is unchanged, and queue old-file cleanup in the same database transaction.
- Direct Google Drive objects are skipped for storage-class transitions.
- Unsupported storage classes (such as `DEEP_ARCHIVE`) or malformed XML are rejected as a whole rather than partially applied.
