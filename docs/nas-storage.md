# Attached NAS storage (Linux)

Mount the export on the FBS host first. For a target called `archive` mounted at
`/mnt/backup`, verify its source with `findmnt --mountpoint /mnt/backup`. On the
verified volume, provision a dedicated writable directory `.fbs-archive`.
FBS owns that directory, including orphan cleanup; do not put unrelated files
inside it. Keep the mount separate from the local FBS data directory.

Set `FBS_NAS_CONFIG` to a JSON file, for example:

    {"targets":{"archive":{"mount":"/mnt/backup","source":"nas:/exports/backup"}},"classes":{"STANDARD_IA":"archive"}}

An ordinary S3 PUT using STANDARD_IA now uses that mount. Unmapped classes use
local storage. Reads and deletes use the saved target, even if the mapping
changes. Keep old target IDs registered while they own objects. FBS checks the
actual opened mount and fails closed if it disappears or is replaced. After
an intentional remount verify the source and restart FBS. Configuration is
optional; local deployments do not need a mount. Multipart uploads and copies
pin the storage class and target selected at initiation until completion or
abort; see [S3 API](./s3-api.md).
