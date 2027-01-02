package metadata

import (
	"container/list"
	"context"
	"maps"
	"sync"
)

type cacheKind uint8

const (
	cacheKindBucket cacheKind = iota + 1
	cacheKindObject

	bucketCacheOverhead = int64(128)
	objectCacheOverhead = int64(272)
)

type cacheKey struct {
	kind       cacheKind
	bucketName string
	objectKey  string
}

type cacheValue struct {
	bucket *Bucket
	object *Object
}

type cacheEntry struct {
	key   cacheKey
	value cacheValue
	size  int64
}

type MetadataCache struct {
	mu       sync.Mutex
	revision uint64
	maxBytes int64
	used     int64
	lru      *list.List
	entries  map[cacheKey]*list.Element
}

func NewMetadataCache(maxBytes int64) *MetadataCache {
	return &MetadataCache{
		maxBytes: maxBytes,
		lru:      list.New(),
		entries:  make(map[cacheKey]*list.Element),
	}
}

func (c *MetadataCache) getBucket(name string) (*Bucket, bool) {
	if c == nil || c.maxBytes <= 0 {
		return nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	element, ok := c.entries[bucketKey(name)]
	if !ok {
		return nil, false
	}
	c.lru.MoveToFront(element)

	entry := element.Value.(*cacheEntry)
	return cloneBucket(entry.value.bucket), true
}

func (c *MetadataCache) putBucket(bucket *Bucket) {
	if c == nil || c.maxBytes <= 0 || bucket == nil {
		return
	}

	c.put(cacheEntry{
		key:   bucketKey(bucket.Name),
		value: cacheValue{bucket: cloneBucket(bucket)},
		size:  estimateBucketSize(bucket),
	})
}

func (c *MetadataCache) getObject(bucketName, key string) (*Object, bool) {
	if c == nil || c.maxBytes <= 0 {
		return nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	element, ok := c.entries[objectKey(bucketName, key)]
	if !ok {
		return nil, false
	}
	c.lru.MoveToFront(element)

	entry := element.Value.(*cacheEntry)
	return cloneObject(entry.value.object), true
}

func (c *MetadataCache) putObject(object *Object) {
	if c == nil || c.maxBytes <= 0 || object == nil {
		return
	}

	c.put(cacheEntry{
		key:   objectKey(object.BucketName, object.Key),
		value: cacheValue{object: cloneObject(object)},
		size:  estimateObjectSize(object),
	})
}

func (c *MetadataCache) evictBucket(name string) {
	if c == nil || c.maxBytes <= 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.revision++
	c.removeLocked(bucketKey(name))
	for key := range c.entries {
		if key.kind == cacheKindObject && key.bucketName == name {
			c.removeLocked(key)
		}
	}
}

func (c *MetadataCache) evictObject(bucketName, key string) {
	if c == nil || c.maxBytes <= 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.revision++
	c.removeLocked(objectKey(bucketName, key))
}

func (c *MetadataCache) evictObjectsInBucket(bucketName string) {
	if c == nil || c.maxBytes <= 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.revision++
	for key := range c.entries {
		if key.kind == cacheKindObject && key.bucketName == bucketName {
			c.removeLocked(key)
		}
	}
}

func (c *MetadataCache) put(entry cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(entry)
}

func (c *MetadataCache) putLocked(entry cacheEntry) {
	if existing, ok := c.entries[entry.key]; ok {
		c.removeElementLocked(existing)
	}

	element := c.lru.PushFront(&entry)
	c.entries[entry.key] = element
	c.used += entry.size
	c.evictOverBudgetLocked()
}

func (c *MetadataCache) evictOverBudgetLocked() {
	for c.used > c.maxBytes {
		element := c.lru.Back()
		if element == nil {
			return
		}
		c.removeElementLocked(element)
	}
}

func (c *MetadataCache) removeLocked(key cacheKey) {
	element, ok := c.entries[key]
	if !ok {
		return
	}
	c.removeElementLocked(element)
}

func (c *MetadataCache) removeElementLocked(element *list.Element) {
	entry := element.Value.(*cacheEntry)
	delete(c.entries, entry.key)
	c.used -= entry.size
	c.lru.Remove(element)
}

func bucketKey(name string) cacheKey {
	return cacheKey{kind: cacheKindBucket, bucketName: name}
}

func objectKey(bucketName, key string) cacheKey {
	return cacheKey{kind: cacheKindObject, bucketName: bucketName, objectKey: key}
}

func estimateBucketSize(bucket *Bucket) int64 {
	size := bucketCacheOverhead + int64(len(bucket.Name)+len(bucket.OwnerID)+len(bucket.VersioningStatus)+len(bucket.ObjectLockDefaultMode)+len(bucket.PolicyJSON)+len(bucket.PublicAccessBlockJSON)+len(bucket.OwnershipControls)+len(bucket.ACLJSON)+len(bucket.CORSJSON)+len(bucket.EncryptionJSON)+len(bucket.NotificationJSON)+len(bucket.WebsiteJSON)+len(bucket.LoggingJSON)+len(bucket.ReplicationJSON))
	for k, v := range bucket.Tags {
		size += 64 + int64(len(k)+len(v))
	}
	return size
}

func estimateObjectSize(object *Object) int64 {
	size := objectCacheOverhead + int64(len(object.ID)+len(object.BucketName)+len(object.Key)+len(object.VersionID)+len(object.ETag)+len(object.ContentType)+len(object.ContentEncoding)+len(object.ContentDisposition)+len(object.ContentLanguage)+len(object.CacheControl)+len(object.Expires)+len(object.StoragePath)+len(object.StorageClass)+len(object.ChecksumCRC32)+len(object.ChecksumCRC32C)+len(object.ChecksumCRC64NVME)+len(object.ChecksumSHA1)+len(object.ChecksumSHA256)+len(object.RetentionMode)+len(object.RetainUntilDate)+len(object.LegalHoldStatus)+len(object.ACLJSON)+len(object.SSEAlgorithm)+len(object.SSEKeyMD5)+len(object.SSEEncryptedDEK)+len(object.ReplicationStatus))
	if object.UserMetadata != nil {
		size += 64 // map header and initial allocation
	}
	for key, value := range object.UserMetadata {
		size += 64 + int64(len(key)+len(value)) // string headers and map slots
	}
	for key, value := range object.Tags {
		size += 64 + int64(len(key)+len(value))
	}
	for _, part := range object.Parts {
		size += 96 + int64(len(part.ETag)+len(part.ChecksumCRC32)+len(part.ChecksumCRC32C)+len(part.ChecksumCRC64NVME)+len(part.ChecksumSHA1)+len(part.ChecksumSHA256))
	}
	return size
}

func cloneBucket(bucket *Bucket) *Bucket {
	if bucket == nil {
		return nil
	}
	copied := *bucket
	copied.Tags = maps.Clone(bucket.Tags)
	return &copied
}

func cloneObject(object *Object) *Object {
	if object == nil {
		return nil
	}
	copied := *object
	copied.UserMetadata = maps.Clone(object.UserMetadata)
	copied.Tags = maps.Clone(object.Tags)
	if len(object.Parts) > 0 {
		copied.Parts = append([]ObjectPart(nil), object.Parts...)
	}
	return &copied
}

type cachedBucketRepository struct {
	delegate BucketRepository
	cache    *MetadataCache
}

func NewCachedBucketRepository(delegate BucketRepository, cache *MetadataCache) BucketRepository {
	return &cachedBucketRepository{delegate: delegate, cache: cache}
}

func (r *cachedBucketRepository) Create(ctx context.Context, bucket *Bucket) error {
	defer r.cache.evictBucket(bucket.Name)
	if err := r.delegate.Create(ctx, bucket); err != nil {
		return err
	}
	return nil
}

func (r *cachedBucketRepository) GetByName(ctx context.Context, name string) (*Bucket, error) {
	for {
		revision := r.cache.currentRevision()
		if bucket, ok := r.cache.getBucket(name); ok {
			return bucket, nil
		}
		bucket, err := r.delegate.GetByName(ctx, name)
		if err != nil {
			return nil, err
		}
		if r.cache.publishBucket(bucket, revision) {
			return cloneBucket(bucket), nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func (r *cachedBucketRepository) List(ctx context.Context) ([]Bucket, error) {
	return r.delegate.List(ctx)
}

func (r *cachedBucketRepository) ListByOwner(ctx context.Context, ownerID string) ([]Bucket, error) {
	return r.delegate.ListByOwner(ctx, ownerID)
}

func (r *cachedBucketRepository) ListByNames(ctx context.Context, names []string) ([]Bucket, error) {
	return r.delegate.ListByNames(ctx, names)
}

func (r *cachedBucketRepository) UpdateOwner(ctx context.Context, name, ownerID string, expectedOwnerID string) error {
	defer r.cache.evictBucket(name)
	if err := r.delegate.UpdateOwner(ctx, name, ownerID, expectedOwnerID); err != nil {
		return err
	}
	return nil
}

func (r *cachedBucketRepository) UpdateVersioning(ctx context.Context, name, status string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateVersioning(ctx, name, status)
}

func (r *cachedBucketRepository) UpdateObjectLock(ctx context.Context, name string, enabled bool, mode string, days, years int) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateObjectLock(ctx, name, enabled, mode, days, years)
}

func (r *cachedBucketRepository) UpdateTags(ctx context.Context, name string, tags map[string]string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateTags(ctx, name, tags)
}

func (r *cachedBucketRepository) UpdatePolicy(ctx context.Context, name, policyJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdatePolicy(ctx, name, policyJSON)
}

func (r *cachedBucketRepository) UpdatePublicAccessBlock(ctx context.Context, name, blockJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdatePublicAccessBlock(ctx, name, blockJSON)
}

func (r *cachedBucketRepository) UpdateOwnershipControls(ctx context.Context, name, ownership string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateOwnershipControls(ctx, name, ownership)
}

func (r *cachedBucketRepository) UpdateACL(ctx context.Context, name, aclJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateACL(ctx, name, aclJSON)
}

func (r *cachedBucketRepository) UpdateCORS(ctx context.Context, name, corsJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateCORS(ctx, name, corsJSON)
}

func (r *cachedBucketRepository) UpdateEncryption(ctx context.Context, name, encryptionJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateEncryption(ctx, name, encryptionJSON)
}

func (r *cachedBucketRepository) UpdateNotification(ctx context.Context, name, notificationJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateNotification(ctx, name, notificationJSON)
}

func (r *cachedBucketRepository) UpdateWebsite(ctx context.Context, name, websiteJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateWebsite(ctx, name, websiteJSON)
}

func (r *cachedBucketRepository) UpdateLogging(ctx context.Context, name, loggingJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateLogging(ctx, name, loggingJSON)
}

func (r *cachedBucketRepository) UpdateReplication(ctx context.Context, name, replicationJSON string) error {
	defer r.cache.evictBucket(name)
	return r.delegate.UpdateReplication(ctx, name, replicationJSON)
}

func (r *cachedBucketRepository) Delete(ctx context.Context, name string) error {
	defer r.cache.evictBucket(name)
	if err := r.delegate.Delete(ctx, name); err != nil {
		return err
	}
	return nil
}

func (r *cachedBucketRepository) DeleteWithObjects(ctx context.Context, name string) ([]Object, error) {
	defer r.cache.evictBucket(name)
	return r.delegate.DeleteWithObjects(ctx, name)
}

type cachedObjectRepository struct {
	delegate ObjectRepository
	cache    *MetadataCache
}

func NewCachedObjectRepository(delegate ObjectRepository, cache *MetadataCache) ObjectRepository {
	return &cachedObjectRepository{delegate: delegate, cache: cache}
}

// InvalidateObjectCache refreshes reads after a write committed outside the wrapper,
// such as multipart completion. Publishing the caller's row could race a later write.
func InvalidateObjectCache(repo ObjectRepository, bucketName, key string) {
	if cached, ok := repo.(*cachedObjectRepository); ok {
		cached.cache.evictObject(bucketName, key)
	}
}

func (r *cachedObjectRepository) Create(ctx context.Context, object *Object) error {
	defer r.cache.evictObject(object.BucketName, object.Key)
	if err := r.delegate.Create(ctx, object); err != nil {
		return err
	}
	return nil
}

func (r *cachedObjectRepository) GetByKey(ctx context.Context, bucketName, key string) (*Object, error) {
	for {
		revision := r.cache.currentRevision()
		if object, ok := r.cache.getObject(bucketName, key); ok {
			return object, nil
		}
		object, err := r.delegate.GetByKey(ctx, bucketName, key)
		if err != nil {
			return nil, err
		}
		if r.cache.publishObject(object, revision) {
			return cloneObject(object), nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func (r *cachedObjectRepository) List(ctx context.Context, bucketName, prefix, startAfter string, maxKeys int) ([]Object, bool, error) {
	return r.delegate.List(ctx, bucketName, prefix, startAfter, maxKeys)
}

func (r *cachedObjectRepository) ListDelimited(ctx context.Context, bucketName, prefix, startAfter, delimiter string, maxKeys int) ([]DelimitedListEntry, error) {
	return r.delegate.ListDelimited(ctx, bucketName, prefix, startAfter, delimiter, maxKeys)
}

func (r *cachedObjectRepository) Delete(ctx context.Context, bucketName, key string) error {
	defer r.cache.evictObject(bucketName, key)
	if err := r.delegate.Delete(ctx, bucketName, key); err != nil {
		return err
	}
	return nil
}

func (r *cachedObjectRepository) DeleteAllInBucket(ctx context.Context, bucketName string) error {
	defer r.cache.evictObjectsInBucket(bucketName)
	if err := r.delegate.DeleteAllInBucket(ctx, bucketName); err != nil {
		return err
	}
	return nil
}
