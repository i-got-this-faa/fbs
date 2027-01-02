package s3

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
)

const sseAlgorithmAES256 = "AES256"

type BucketEncryptionConfig struct {
	XMLName xml.Name               `xml:"ServerSideEncryptionConfiguration" json:"-"`
	Xmlns   string                 `xml:"xmlns,attr,omitempty" json:"-"`
	Rules   []BucketEncryptionRule `xml:"Rule" json:"rules"`
}

type BucketEncryptionRule struct {
	ApplyByDefault   *ApplyServerSideEncryption `xml:"ApplyServerSideEncryptionByDefault,omitempty" json:"apply_by_default,omitempty"`
	BucketKeyEnabled bool                       `xml:"BucketKeyEnabled,omitempty" json:"bucket_key_enabled,omitempty"`
}

type ApplyServerSideEncryption struct {
	SSEAlgorithm   string `xml:"SSEAlgorithm" json:"sse_algorithm"`
	KMSMasterKeyID string `xml:"KMSMasterKeyID,omitempty" json:"kms_master_key_id,omitempty"`
}

func parseBucketEncryption(bucket *metadata.Bucket) *BucketEncryptionConfig {
	if bucket == nil || strings.TrimSpace(bucket.EncryptionJSON) == "" {
		return nil
	}
	var cfg BucketEncryptionConfig
	if err := json.Unmarshal([]byte(bucket.EncryptionJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func bucketDefaultAES256(bucket *metadata.Bucket) bool {
	cfg := parseBucketEncryption(bucket)
	if cfg == nil {
		return false
	}
	for _, r := range cfg.Rules {
		if r.ApplyByDefault != nil && r.ApplyByDefault.SSEAlgorithm == sseAlgorithmAES256 {
			return true
		}
	}
	return false
}

func (h *ObjectHandlers) GetBucketEncryption(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetEncryptionConfiguration, "", "")
	if !ok {
		return
	}
	cfg := parseBucketEncryption(bucket)
	if cfg == nil || len(cfg.Rules) == 0 {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchEncryptionConfig, "The server side encryption configuration was not found")
		return
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketEncryption(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutEncryptionConfiguration, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg BucketEncryptionConfig
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "ServerSideEncryptionConfiguration" || len(cfg.Rules) != 1 || cfg.Rules[0].ApplyByDefault == nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	algo := strings.TrimSpace(cfg.Rules[0].ApplyByDefault.SSEAlgorithm)
	switch algo {
	case sseAlgorithmAES256:
		if cfg.Rules[0].ApplyByDefault.KMSMasterKeyID != "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "KMSMasterKeyID is not valid with AES256.")
			return
		}
	case "aws:kms", "aws:kms:dsse":
		h.NotImplemented(w, r)
		return
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "Unsupported SSEAlgorithm.")
		return
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdateEncryption(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update bucket encryption", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteBucketEncryption(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutEncryptionConfiguration, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateEncryption(r.Context(), bucketName, ""); err != nil {
		h.logError("delete bucket encryption", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type resolvedEncryption struct {
	algorithm    string
	keyMD5       string
	encryptedDEK string
	rawKey       []byte
}

func (e resolvedEncryption) isSSE_C() bool {
	return e.keyMD5 != ""
}

func (e resolvedEncryption) isSSE_S3() bool {
	return e.encryptedDEK != ""
}

func (h *ObjectHandlers) masterEncryptionKey() ([]byte, error) {
	if len(h.EncryptionKey) == 32 {
		return h.EncryptionKey, nil
	}
	return nil, s3crypto.ErrInvalidKey
}

func parseSSECHeaders(r *http.Request, algoHeader, keyHeader, md5Header string) (rawKey []byte, keyMD5 string, present bool, errMsg string) {
	algo := strings.TrimSpace(r.Header.Get(algoHeader))
	keyB64 := strings.TrimSpace(r.Header.Get(keyHeader))
	md5B64 := strings.TrimSpace(r.Header.Get(md5Header))
	if algo == "" && keyB64 == "" && md5B64 == "" {
		return nil, "", false, ""
	}
	if algo == "" || keyB64 == "" || md5B64 == "" {
		return nil, "", true, "All three SSE-C headers (algorithm, key, key-MD5) must be provided."
	}
	if algo != sseAlgorithmAES256 {
		return nil, "", true, "The encryption algorithm you provided is not valid. Only AES256 is supported."
	}
	decodedKey, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil || len(decodedKey) != 32 {
		return nil, "", true, "The secret key was invalid - too short or not valid base64 for AES-256."
	}
	sum := md5.Sum(decodedKey)
	actualMD5 := base64.StdEncoding.EncodeToString(sum[:])
	if actualMD5 != md5B64 {
		return nil, "", true, "The calculated MD5 hash of the key did not match the hash that was provided."
	}
	return decodedKey, actualMD5, true, ""
}

func (h *ObjectHandlers) parseWriteEncryption(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket) (resolvedEncryption, bool) {
	sseHeader := strings.TrimSpace(r.Header.Get("x-amz-server-side-encryption"))
	if strings.EqualFold(sseHeader, "aws:kms") || strings.EqualFold(sseHeader, "aws:kms:dsse") ||
		strings.TrimSpace(r.Header.Get("x-amz-server-side-encryption-aws-kms-key-id")) != "" ||
		strings.TrimSpace(r.Header.Get("x-amz-server-side-encryption-context")) != "" {
		h.NotImplemented(w, r)
		return resolvedEncryption{}, false
	}

	rawSSECKey, ssecMD5, hasSSEC, ssecErr := parseSSECHeaders(
		r,
		"x-amz-server-side-encryption-customer-algorithm",
		"x-amz-server-side-encryption-customer-key",
		"x-amz-server-side-encryption-customer-key-md5",
	)
	if hasSSEC && sseHeader != "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Server Side Encryption with Customer provided key cannot be combined with SSE-S3.")
		return resolvedEncryption{}, false
	}
	if ssecErr != "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, ssecErr)
		return resolvedEncryption{}, false
	}
	if hasSSEC {
		return resolvedEncryption{
			algorithm: sseAlgorithmAES256,
			keyMD5:    ssecMD5,
			rawKey:    rawSSECKey,
		}, true
	}

	if sseHeader != "" && sseHeader != sseAlgorithmAES256 {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "The encryption method specified is not supported.")
		return resolvedEncryption{}, false
	}

	if sseHeader == sseAlgorithmAES256 || bucketDefaultAES256(bucket) {
		kek, err := h.masterEncryptionKey()
		if err != nil {
			h.logError("missing SSE-S3 master key", err, bucket.Name, "", "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return resolvedEncryption{}, false
		}
		dek, err := s3crypto.GenerateDEK()
		if err != nil {
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return resolvedEncryption{}, false
		}
		wrapped, err := s3crypto.WrapKey(kek, dek)
		if err != nil {
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return resolvedEncryption{}, false
		}
		return resolvedEncryption{
			algorithm:    sseAlgorithmAES256,
			encryptedDEK: wrapped,
			rawKey:       dek,
		}, true
	}

	return resolvedEncryption{}, true
}

func (h *ObjectHandlers) resolveReadEncryptionKey(w http.ResponseWriter, r *http.Request, obj *metadata.Object, copySource bool) ([]byte, bool) {
	algoH := "x-amz-server-side-encryption-customer-algorithm"
	keyH := "x-amz-server-side-encryption-customer-key"
	md5H := "x-amz-server-side-encryption-customer-key-md5"
	if copySource {
		algoH = "x-amz-copy-source-server-side-encryption-customer-algorithm"
		keyH = "x-amz-copy-source-server-side-encryption-customer-key"
		md5H = "x-amz-copy-source-server-side-encryption-customer-key-md5"
	}

	rawSSECKey, ssecMD5, hasSSEC, ssecErr := parseSSECHeaders(r, algoH, keyH, md5H)
	if ssecErr != "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, ssecErr)
		return nil, false
	}

	if obj.SSEKeyMD5 != "" {
		if !hasSSEC {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "The object was stored using a form of Server Side Encryption. The correct parameters must be provided to retrieve the object.")
			return nil, false
		}
		if ssecMD5 != obj.SSEKeyMD5 {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Requests specifying Server Side Encryption with Customer provided keys must provide the correct secret key.")
			return nil, false
		}
		return rawSSECKey, true
	}

	if hasSSEC {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "The object was not stored using Server Side Encryption with Customer provided keys.")
		return nil, false
	}

	if obj.SSEEncryptedDEK != "" {
		kek, err := h.masterEncryptionKey()
		if err != nil {
			h.logError("missing SSE-S3 master key for read", err, obj.BucketName, obj.Key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		dek, err := s3crypto.UnwrapKey(kek, obj.SSEEncryptedDEK)
		if err != nil {
			h.logError("unwrap SSE-S3 DEK", err, obj.BucketName, obj.Key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		return dek, true
	}

	return nil, true
}

func setEncryptionResponseHeaders(w http.ResponseWriter, obj *metadata.Object) {
	if obj == nil || obj.SSEAlgorithm == "" {
		return
	}
	if obj.SSEKeyMD5 != "" {
		w.Header().Set("x-amz-server-side-encryption-customer-algorithm", obj.SSEAlgorithm)
		w.Header().Set("x-amz-server-side-encryption-customer-key-md5", obj.SSEKeyMD5)
		return
	}
	if obj.SSEEncryptedDEK != "" {
		w.Header().Set("x-amz-server-side-encryption", obj.SSEAlgorithm)
	}
}

func setEncryptionWriteResponseHeaders(w http.ResponseWriter, enc resolvedEncryption) {
	if enc.algorithm == "" {
		return
	}
	if enc.isSSE_C() {
		w.Header().Set("x-amz-server-side-encryption-customer-algorithm", enc.algorithm)
		w.Header().Set("x-amz-server-side-encryption-customer-key-md5", enc.keyMD5)
		return
	}
	if enc.isSSE_S3() {
		w.Header().Set("x-amz-server-side-encryption", enc.algorithm)
	}
}

func (h *ObjectHandlers) openDecryptedObject(ctx context.Context, obj *metadata.Object, rawKey []byte) (io.ReadSeekCloser, error) {
	f, err := h.openStoredObject(ctx, obj)
	if err != nil || len(rawKey) == 0 {
		return f, err
	}
	if obj.SSEKeyMD5 != "" && obj.IsMultipart && len(obj.Parts) > 0 {
		segments := make([]s3crypto.Segment, 0, len(obj.Parts))
		var plainOff, cipherOff int64
		for _, p := range obj.Parts {
			cs := s3crypto.EncryptedSize(p.Size)
			segments = append(segments, s3crypto.Segment{
				PlainOffset:  plainOff,
				PlainSize:    p.Size,
				CipherOffset: cipherOff,
				CipherSize:   cs,
			})
			plainOff += p.Size
			cipherOff += cs
		}
		dec, decErr := s3crypto.OpenDecryptSegments(f, rawKey, segments)
		if decErr != nil {
			_ = f.Close()
			return nil, decErr
		}
		return dec, nil
	}
	dec, decErr := s3crypto.OpenDecrypt(f, rawKey, obj.Size)
	if decErr != nil {
		_ = f.Close()
		return nil, decErr
	}
	return dec, nil
}

// isDecryptAuthError reports whether err is a client SSE-C key authentication failure.
func isDecryptAuthError(err error) bool {
	return errors.Is(err, s3crypto.ErrDecryptFailed) || errors.Is(err, s3crypto.ErrInvalidKey)
}
