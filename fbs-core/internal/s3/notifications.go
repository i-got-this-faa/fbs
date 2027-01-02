package s3

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
	"time"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type NotificationConfigurationXML struct {
	XMLName        xml.Name                    `xml:"NotificationConfiguration" json:"-"`
	Xmlns          string                      `xml:"xmlns,attr,omitempty" json:"-"`
	TopicConfigs   []NotificationTargetConfig  `xml:"TopicConfiguration,omitempty" json:"topics,omitempty"`
	QueueConfigs   []NotificationTargetConfig  `xml:"QueueConfiguration,omitempty" json:"queues,omitempty"`
	CloudFunctions []NotificationTargetConfig  `xml:"CloudFunctionConfiguration,omitempty" json:"functions,omitempty"`
}

type NotificationTargetConfig struct {
	ID            string                  `xml:"Id,omitempty" json:"id,omitempty"`
	Topic         string                  `xml:"Topic,omitempty" json:"topic,omitempty"`
	Queue         string                  `xml:"Queue,omitempty" json:"queue,omitempty"`
	CloudFunction string                  `xml:"CloudFunction,omitempty" json:"cloud_function,omitempty"`
	Events        []string                `xml:"Event" json:"events"`
	Filter        *NotificationFilterXML  `xml:"Filter,omitempty" json:"filter,omitempty"`
}

type NotificationFilterXML struct {
	S3Key *NotificationS3KeyFilter `xml:"S3Key,omitempty" json:"s3_key,omitempty"`
}

type NotificationS3KeyFilter struct {
	Rules []NotificationFilterRule `xml:"FilterRule" json:"rules"`
}

type NotificationFilterRule struct {
	Name  string `xml:"Name" json:"name"`
	Value string `xml:"Value" json:"value"`
}

func (t NotificationTargetConfig) destination() string {
	switch {
	case t.Topic != "":
		return t.Topic
	case t.Queue != "":
		return t.Queue
	default:
		return t.CloudFunction
	}
}

func parseBucketNotification(bucket *metadata.Bucket) *NotificationConfigurationXML {
	if bucket == nil || strings.TrimSpace(bucket.NotificationJSON) == "" {
		return nil
	}
	var cfg NotificationConfigurationXML
	if err := json.Unmarshal([]byte(bucket.NotificationJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func (h *ObjectHandlers) GetBucketNotification(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketNotification, "", "")
	if !ok {
		return
	}
	cfg := parseBucketNotification(bucket)
	if cfg == nil {
		cfg = &NotificationConfigurationXML{}
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketNotification(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketNotification, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg NotificationConfigurationXML
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "NotificationConfiguration" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	all := append(append([]NotificationTargetConfig(nil), cfg.TopicConfigs...), cfg.QueueConfigs...)
	all = append(all, cfg.CloudFunctions...)
	for _, t := range all {
		if strings.TrimSpace(t.destination()) == "" || len(t.Events) == 0 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Notification configuration requires a destination and at least one Event.")
			return
		}
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if len(all) == 0 {
		encoded = nil
	}
	if err := h.Buckets.UpdateNotification(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update bucket notification", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type s3EventPayload struct {
	Records []s3EventRecord `json:"Records"`
}

type s3EventRecord struct {
	EventVersion string      `json:"eventVersion"`
	EventSource  string      `json:"eventSource"`
	EventTime    string      `json:"eventTime"`
	EventName    string      `json:"eventName"`
	S3           s3EventBody `json:"s3"`
}

type s3EventBody struct {
	Bucket s3EventBucket `json:"bucket"`
	Object s3EventObject `json:"object"`
}

type s3EventBucket struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

type s3EventObject struct {
	Key       string `json:"key"`
	Size      int64  `json:"size"`
	ETag      string `json:"eTag,omitempty"`
	VersionID string `json:"versionId,omitempty"`
}

func (h *ObjectHandlers) emitBucketNotification(bucket *metadata.Bucket, eventName string, obj *metadata.Object) {
	if bucket == nil || obj == nil || strings.TrimSpace(bucket.NotificationJSON) == "" {
		return
	}
	cfg := parseBucketNotification(bucket)
	if cfg == nil {
		return
	}
	all := append(append([]NotificationTargetConfig(nil), cfg.TopicConfigs...), cfg.QueueConfigs...)
	all = append(all, cfg.CloudFunctions...)

	var urls []string
	for _, target := range all {
		dest := strings.TrimSpace(target.destination())
		if !strings.HasPrefix(dest, "http://") && !strings.HasPrefix(dest, "https://") {
			continue
		}
		if !notificationEventMatches(target.Events, eventName) {
			continue
		}
		if !notificationKeyMatches(target.Filter, obj.Key) {
			continue
		}
		urls = append(urls, dest)
	}
	if len(urls) == 0 {
		return
	}

	payload, err := json.Marshal(s3EventPayload{
		Records: []s3EventRecord{{
			EventVersion: "2.1",
			EventSource:  "aws:s3",
			EventTime:    h.now().Format(time.RFC3339),
			EventName:    strings.TrimPrefix(eventName, "s3:"),
			S3: s3EventBody{
				Bucket: s3EventBucket{Name: bucket.Name, ARN: "arn:aws:s3:::" + bucket.Name},
				Object: s3EventObject{
					Key:       url.QueryEscape(obj.Key),
					Size:      obj.Size,
					ETag:      unquoteETag(obj.ETag),
					VersionID: obj.VersionID,
				},
			},
		}},
	})
	if err != nil {
		return
	}

	client := h.WebhookClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	for _, targetURL := range urls {
		go deliverWebhookWithRetry(client, targetURL, payload)
	}
}

func deliverWebhookWithRetry(client *http.Client, targetURL string, payload []byte) {
	backoff := 100 * time.Millisecond
	for attempt := range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		cancel()
		if err == nil && resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return
		}
		if attempt < 2 {
			time.Sleep(backoff)
			backoff *= 2
		}
	}
}

func notificationEventMatches(patterns []string, eventName string) bool {
	for _, p := range patterns {
		if p == eventName {
			return true
		}
		if prefix, ok := strings.CutSuffix(p, ":*"); ok && strings.HasPrefix(eventName, prefix+":") {
			return true
		}
	}
	return false
}

func notificationKeyMatches(filter *NotificationFilterXML, key string) bool {
	if filter == nil || filter.S3Key == nil {
		return true
	}
	for _, r := range filter.S3Key.Rules {
		switch strings.ToLower(strings.TrimSpace(r.Name)) {
		case "prefix":
			if !strings.HasPrefix(key, r.Value) {
				return false
			}
		case "suffix":
			if !strings.HasSuffix(key, r.Value) {
				return false
			}
		}
	}
	return true
}
