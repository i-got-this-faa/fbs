# Online lifecycle transition
Configure distinct STANDARD and STANDARD_IA storage targets before installing a rule. The current object remains readable during migration. S3 owners/admins can submit one bucket rule via the SDK or AWS CLI:

```sh
aws --endpoint-url "$FBS_ENDPOINT" s3api put-bucket-lifecycle-configuration --bucket logs --lifecycle-configuration '{"Rules":[{"ID":"cool-logs","Filter":{"Prefix":"logs/"},"Status":"Enabled","Transitions":[{"Days":30,"StorageClass":"STANDARD_IA"}]}]}'
aws --endpoint-url "$FBS_ENDPOINT" s3api get-bucket-lifecycle-configuration --bucket logs
aws --endpoint-url "$FBS_ENDPOINT" s3api delete-bucket-lifecycle --bucket logs
```

At startup and hourly, the worker checks current STANDARD objects of at least 128 KiB against the enabled prefix and age (30 to 36500 days since modification, rounded up to UTC midnight). An empty prefix matches the whole bucket. Disabled rules are stored but not run. Changing/removing a rule prevents an already-staged transfer publishing under the old rule. Previously completed transitions are not reversed.

Copies are staged at unique paths and read back to verify size and SHA-256. Only an unchanged object generation can switch metadata. A committed switch queues old-file cleanup in the same database transaction. Startup reconciliation removes abandoned stages; failed old-file removals are retried. Failed or interrupted reads/copies leave the original row and bytes intact. Direct Google Drive objects are not selected.

No noncurrent version actions, expirations, multipart abort, tags, AND filters, absolute dates, or multiple rules/transitions are supported by this online rule. Unsupported XML is rejected as a whole, not partially applied. For archival transitions to AWS S3 Glacier Flexible Retrieval (`GLACIER`) and `RestoreObject`, see [Archive Restores](./archive-restores.md).
