# Archive restores

FBS can transition eligible STANDARD objects into AWS S3 Glacier Flexible Retrieval
(`GLACIER`). This is not a NAS label or Google Drive class. FBS sends a checked
Glacier upload to S3; it never swaps the current generation until the provider
acknowledges its SHA-256. The retention rule is applied in FBS; do not configure
a competing upstream lifecycle rule for the same prefix.

Set `FBS_ARCHIVE_S3_BUCKET` to a dedicated general-purpose bucket and select
`AWS_REGION` and the normal AWS SDK credential chain (prefer an instance or
task role). Limit the role to object PUT, GET/HEAD, DELETE and RestoreObject under
`fbs-archive/`. Use an unversioned dedicated bucket or manage old versions
yourself. Glacier storage, retrieval and early deletion can incur AWS charges.

The FBS bucket lifecycle rule uses one prefix filter and one `GLACIER` transition.
The worker skips objects below 128 KiB and those larger than the checked
5,000,000,000-byte single PUT limit. Direct GLACIER uploads are not supported.
Keep the archive provider and region configured while archived objects exist.

Run `aws s3api restore-object --bucket BUCKET --key KEY --restore-request
'{"Days":1,"GlacierJobParameters":{"Tier":"Standard"}}'` against the FBS endpoint.
FBS supports Standard retrieval and 1–365 days. A new request returns 202; active
requests return RestoreAlreadyInProgress. HEAD gives the pending or restored
state in x-amz-restore. Before restoration, during retrieval and after expiry,
GET returns InvalidObjectState. A successful restore stages a local temporary
online copy; standalone online objects stay directly readable. Re-request to
extend an active restored copy or retry an interrupted restore. FBS expires its
copy at the UTC day boundary; AWS separately manages its provider-side copy.

FBS admits up to two simultaneous restores and reserves at most 20 GB of its
data volume for in-progress and unexpired copies. An exhausted limit returns
`SlowDown`; retry after another restore completes or a stored copy expires.
Allow separate headroom for the worker’s single archive upload staging file
(up to 5 GB). Unfinished staging files are removed during startup.
