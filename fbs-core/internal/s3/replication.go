package s3

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

const (
	replicationStatusPending   = "PENDING"
	replicationStatusCompleted = "COMPLETED"
	replicationStatusFailed    = "FAILED"
	replicationStatusReplica   = "REPLICA"
)

type ReplicationConfigurationXML struct {
	XMLName xml.Name             `xml:"ReplicationConfiguration" json:"-"`
	Xmlns   string               `xml:"xmlns,attr,omitempty" json:"-"`
	Role    string               `xml:"Role" json:"role"`
	Rules   []ReplicationRuleXML `xml:"Rule" json:"rules"`
}

type ReplicationRuleXML struct {
	ID                      string                        `xml:"ID,omitempty" json:"id,omitempty"`
	Priority                int                           `xml:"Priority,omitempty" json:"priority,omitempty"`
	Prefix                  string                        `xml:"Prefix,omitempty" json:"prefix,omitempty"`
	Filter                  *ReplicationFilterXML         `xml:"Filter,omitempty" json:"filter,omitempty"`
	Status                  string                        `xml:"Status" json:"status"`
	Destination             ReplicationDestinationXML     `xml:"Destination" json:"destination"`
	DeleteMarkerReplication *ReplicationDeleteMarkerXML   `xml:"DeleteMarkerReplication,omitempty" json:"delete_marker_replication,omitempty"`
}

type ReplicationFilterXML struct {
	Prefix string `xml:"Prefix,omitempty" json:"prefix,omitempty"`
}

type ReplicationDestinationXML struct {
	Bucket       string `xml:"Bucket" json:"bucket"`
	StorageClass string `xml:"StorageClass,omitempty" json:"storage_class,omitempty"`
}

type ReplicationDeleteMarkerXML struct {
	Status string `xml:"Status" json:"status"`
}

func (r ReplicationRuleXML) effectivePrefix() string {
	if r.Filter != nil {
		return r.Filter.Prefix
	}
	return r.Prefix
}

func parseReplicationDestBucket(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, ":s3:::"); idx >= 0 {
		return strings.TrimSpace(raw[idx+len(":s3:::"):])
	}
	return raw
}

func parseBucketReplication(bucket *metadata.Bucket) *ReplicationConfigurationXML {
	if bucket == nil || strings.TrimSpace(bucket.ReplicationJSON) == "" {
		return nil
	}
	var cfg ReplicationConfigurationXML
	if err := json.Unmarshal([]byte(bucket.ReplicationJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func (h *ObjectHandlers) GetBucketReplication(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetReplicationConfiguration, "", "")
	if !ok {
		return
	}
	cfg := parseBucketReplication(bucket)
	if cfg == nil || len(cfg.Rules) == 0 {
		WriteS3Error(w, r, http.StatusNotFound, codeReplicationConfigNotFound, "The replication configuration was not found")
		return
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketReplication(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutReplicationConfiguration, "", "")
	if !ok {
		return
	}
	if bucket.VersioningStatus != metadata.VersioningEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Versioning must be enabled on the bucket to apply a replication configuration.")
		return
	}
	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg ReplicationConfigurationXML
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "ReplicationConfiguration" || len(cfg.Rules) == 0 {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	for _, rule := range cfg.Rules {
		if rule.Status != "Enabled" && rule.Status != "Disabled" {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "Replication rule Status must be Enabled or Disabled.")
			return
		}
		destName := parseReplicationDestBucket(rule.Destination.Bucket)
		if destName == "" || destName == bucketName {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Replication destination bucket must be a distinct existing bucket.")
			return
		}
		destBucket, err := h.Buckets.GetByName(r.Context(), destName)
		if err != nil {
			if errors.Is(err, metadata.ErrBucketNotFound) {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Replication destination bucket does not exist.")
				return
			}
			h.logError("check replication destination", err, destName, "", "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		if destBucket.VersioningStatus != metadata.VersioningEnabled {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Versioning must be enabled on the replication destination bucket.")
			return
		}
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdateReplication(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update bucket replication", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteBucketReplication(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutReplicationConfiguration, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateReplication(r.Context(), bucketName, ""); err != nil {
		h.logError("delete bucket replication", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func matchingReplicationRules(bucket *metadata.Bucket, key string) []ReplicationRuleXML {
	cfg := parseBucketReplication(bucket)
	if cfg == nil {
		return nil
	}
	var out []ReplicationRuleXML
	for _, r := range cfg.Rules {
		if r.Status != "Enabled" {
			continue
		}
		if p := r.effectivePrefix(); p != "" && !strings.HasPrefix(key, p) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// ReplicateObjectVersion copies a versioned object to matching destination buckets
// and updates the source version's replication status to COMPLETED or FAILED.
func (h *ObjectHandlers) ReplicateObjectVersion(ctx context.Context, srcBucket *metadata.Bucket, obj *metadata.Object) {
	if h.Versions == nil || srcBucket == nil || obj == nil || obj.ReplicationStatus == replicationStatusReplica {
		return
	}
	rules := matchingReplicationRules(srcBucket, obj.Key)
	if len(rules) == 0 {
		return
	}
	if obj.SSEKeyMD5 != "" {
		// SSE-C objects cannot be replicated without customer key (matches AWS S3).
		_ = h.Versions.UpdateReplicationStatus(ctx, srcBucket.Name, obj.Key, obj.EffectiveVersionID(), replicationStatusFailed)
		return
	}

	allOK := true
	for _, rule := range rules {
		destName := parseReplicationDestBucket(rule.Destination.Bucket)
		destBucket, err := h.Buckets.GetByName(ctx, destName)
		if err != nil || destBucket.VersioningStatus != metadata.VersioningEnabled {
			allOK = false
			continue
		}
		class := obj.EffectiveStorageClass()
		if rule.Destination.StorageClass == metadata.StorageClassStandard || rule.Destination.StorageClass == metadata.StorageClassStandardIA {
			class = rule.Destination.StorageClass
		}

		srcFile, err := h.openStoredObject(ctx, obj)
		if err != nil {
			allOK = false
			continue
		}
		destPath, _, err := storage.WriteForClass(ctx, h.Storage, class, destName, obj.Key, srcFile)
		_ = srcFile.Close()
		if err != nil {
			allOK = false
			continue
		}

		replica := *obj
		replica.ID = h.newID()
		replica.BucketName = destName
		replica.StoragePath = destPath
		replica.StorageClass = class
		replica.ReplicationStatus = replicationStatusReplica
		if _, err := h.Versions.PutVersion(ctx, destBucket, &replica, "", ""); err != nil {
			h.deleteStoredFile(destPath, "discard failed replica write", destName, obj.Key)
			allOK = false
		}
	}

	status := replicationStatusCompleted
	if !allOK {
		status = replicationStatusFailed
	}
	_ = h.Versions.UpdateReplicationStatus(ctx, srcBucket.Name, obj.Key, obj.EffectiveVersionID(), status)
}

func (h *ObjectHandlers) triggerReplication(srcBucket *metadata.Bucket, obj *metadata.Object) {
	if h.Versions == nil || srcBucket == nil || obj == nil || len(matchingReplicationRules(srcBucket, obj.Key)) == 0 {
		return
	}
	copied := *obj
	bucketCopy := *srcBucket
	if h.SyncReplication {
		h.ReplicateObjectVersion(context.Background(), &bucketCopy, &copied)
		return
	}
	go h.ReplicateObjectVersion(context.Background(), &bucketCopy, &copied)
}
