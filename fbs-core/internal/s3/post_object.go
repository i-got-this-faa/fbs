package s3

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type postResponseXML struct {
	XMLName  xml.Name `xml:"PostResponse"`
	Location string   `xml:"Location"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	ETag     string   `xml:"ETag"`
}

type postPolicyDocument struct {
	Expiration string            `json:"expiration"`
	Conditions []json.RawMessage `json:"conditions"`
}

// IsBrowserPostUpload reports whether r is an S3 multipart/form-data browser
// POST upload to a bucket root (as opposed to POST /{bucket}?delete).
func IsBrowserPostUpload(r *http.Request) bool {
	if r.Method != http.MethodPost || r.URL.Query().Has("delete") {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && strings.EqualFold(mediaType, "multipart/form-data")
}

// PostObject handles S3 presigned browser POST uploads (POST /{bucket} with
// Content-Type: multipart/form-data).
func (h *ObjectHandlers) PostObject(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if bucketName == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") || params["boundary"] == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	mr := multipart.NewReader(r.Body, params["boundary"])
	fields := make(map[string]string)
	var fileBytes []byte
	var fileName string
	hasFile := false

	const maxPostFileSize = 64 << 20
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedPOSTRequest, "The body of your POST request is not well-formed multipart/form-data.")
			return
		}
		name := part.FormName()
		if name == "file" {
			fileName = path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
			limited := io.LimitReader(part, maxPostFileSize+1)
			data, readErr := io.ReadAll(limited)
			_ = part.Close()
			if readErr != nil {
				WriteS3Error(w, r, http.StatusBadRequest, codeMalformedPOSTRequest, "Failed to read uploaded file.")
				return
			}
			if int64(len(data)) > maxPostFileSize {
				WriteS3Error(w, r, http.StatusBadRequest, codeEntityTooLarge, "Your proposed upload exceeds the maximum allowed size.")
				return
			}
			fileBytes = data
			hasFile = true
			// Per AWS S3 POST spec, fields after the file field are ignored.
			break
		}
		val, readErr := io.ReadAll(io.LimitReader(part, 64<<10))
		_ = part.Close()
		if readErr != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedPOSTRequest, "Failed to read POST form field.")
			return
		}
		fields[name] = string(val)
	}

	if !hasFile {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "POST requires a file field.")
		return
	}

	rawKey := formFieldCI(fields, "key")
	if rawKey == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Bucket POST must contain a field named 'key'.")
		return
	}
	key := strings.ReplaceAll(rawKey, "${filename}", fileName)
	if err := storage.ValidateKey(key); err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	principal, ok := h.authenticatePostPolicy(w, r, bucketName, key, int64(len(fileBytes)), fields)
	if !ok {
		return
	}
	r = r.WithContext(auth.WithPrincipal(r.Context(), principal))

	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutObject, key, "")
	if !ok {
		return
	}

	// Build a synthetic request with form headers so checksum, storage class,
	// and unsupported header checks reuse the same S3 logic.
	synthReq := r.Clone(r.Context())
	synthReq.Header = make(http.Header)
	for k, v := range fields {
		lower := strings.ToLower(k)
		switch {
		case lower == "content-type", lower == "content-encoding", lower == "content-disposition",
			lower == "content-language", lower == "cache-control", lower == "expires",
			lower == "content-md5", strings.HasPrefix(lower, "x-amz-meta-"),
			strings.HasPrefix(lower, "x-amz-checksum-"), lower == "x-amz-storage-class",
			lower == "x-amz-acl", lower == "x-amz-server-side-encryption",
			strings.HasPrefix(lower, "x-amz-object-lock-"), lower == "x-amz-tagging":
			synthReq.Header.Set(k, v)
		case lower == "acl":
			synthReq.Header.Set("x-amz-acl", v)
		}
	}
	if h.rejectUnsupportedWriteHeaders(w, synthReq) {
		return
	}

	storageClass, ok := requestDestinationClass(w, synthReq, bucket)
	if !ok {
		return
	}
	var tags map[string]string
	if rawTagging := strings.TrimSpace(formFieldCI(fields, "tagging")); rawTagging != "" {
		var doc taggingXML
		if err := decodeXMLRequest([]byte(rawTagging), &doc); err != nil || doc.XMLName.Local != "Tagging" {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
			return
		}
		tags, err = validateTagEntries(doc.TagSet.Tags, maxObjectTags)
		if err != nil {
			writeTagValidationError(w, r, err)
			return
		}
	} else if rawHeaderTag := synthReq.Header.Get("x-amz-tagging"); rawHeaderTag != "" {
		tags, err = parseTaggingHeader(rawHeaderTag)
		if err != nil {
			writeTagValidationError(w, r, err)
			return
		}
	}
	lockHeaders, ok := h.parseObjectLockWriteHeaders(w, synthReq, bucket)
	if !ok {
		return
	}
	aclJSON, ok := h.parseWriteObjectACL(w, synthReq, bucket)
	if !ok {
		return
	}
	enc, ok := h.parseWriteEncryption(w, synthReq, bucket)
	if !ok {
		return
	}
	pipeline, err := newChecksumPipeline(synthReq)
	if err != nil {
		if errors.Is(err, errInvalidDigest) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidDigest, messageInvalidDigest)
			return
		}
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	counted := &byteCountReader{r: pipeline.Reader(bytes.NewReader(fileBytes))}
	var writeStream io.Reader = counted
	if len(enc.rawKey) > 0 {
		writeStream, err = s3crypto.NewEncryptReader(counted, enc.rawKey)
		if err != nil {
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
	}

	storagePath, _, err := storage.WriteForClass(r.Context(), h.Storage, storageClass, bucketName, key, writeStream)
	if err != nil {
		h.writeStorageMutationError(w, r, err, bucketName, key, "")
		return
	}
	size := counted.n
	if err := pipeline.Validate(); err != nil {
		_ = h.Storage.Delete(r.Context(), storagePath)
		WriteS3Error(w, r, http.StatusBadRequest, codeBadDigest, messageBadDigest)
		return
	}

	now := h.now()
	contentType := strings.TrimSpace(synthReq.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	cs := pipeline.Checksums()
	obj := &metadata.Object{
		ID:                 h.newID(),
		BucketName:         bucketName,
		Key:                key,
		Size:               size,
		ETag:               pipeline.ETag(),
		ContentType:        contentType,
		ContentEncoding:    strings.TrimSpace(synthReq.Header.Get("Content-Encoding")),
		ContentDisposition: strings.TrimSpace(synthReq.Header.Get("Content-Disposition")),
		ContentLanguage:    strings.TrimSpace(synthReq.Header.Get("Content-Language")),
		CacheControl:       strings.TrimSpace(synthReq.Header.Get("Cache-Control")),
		Expires:            strings.TrimSpace(synthReq.Header.Get("Expires")),
		StoragePath:        storagePath,
		StorageClass:       storageClass,
		CreatedAt:          now,
		UpdatedAt:          now,
		UserMetadata:       parseMetadataHeaders(synthReq),
		Tags:               tags,
		RetentionMode:      lockHeaders.retentionMode,
		RetainUntilDate:    lockHeaders.retainUntilDate,
		LegalHoldStatus:    lockHeaders.legalHoldStatus,
		ACLJSON:            aclJSON,
		SSEAlgorithm:       enc.algorithm,
		SSEKeyMD5:          enc.keyMD5,
		SSEEncryptedDEK:    enc.encryptedDEK,
		ChecksumCRC32:      cs["x-amz-checksum-crc32"],
		ChecksumCRC32C:     cs["x-amz-checksum-crc32c"],
		ChecksumCRC64NVME:  cs["x-amz-checksum-crc64nvme"],
		ChecksumSHA1:       cs["x-amz-checksum-sha1"],
		ChecksumSHA256:     cs["x-amz-checksum-sha256"],
	}
	if bucket.VersioningStatus == metadata.VersioningEnabled && len(matchingReplicationRules(bucket, key)) > 0 {
		obj.ReplicationStatus = replicationStatusPending
	}

	var replacedPath string
	if h.Versions != nil && bucket.VersioningStatus != "" {
		replacedPath, err = h.Versions.PutVersion(r.Context(), bucket, obj, "", "")
	} else {
		replacedPath, err = h.Objects.Replace(r.Context(), obj, "", "")
	}
	if err != nil {
		h.logError("create post object metadata", err, bucketName, key, storagePath)
		h.deleteStoredFile(storagePath, "discard failed post object write", bucketName, key)
		h.writeObjectReplaceError(w, r, err)
		return
	}
	h.recordActivity(r, metadata.ActivityPutObject, bucketName, key, size, obj.ETag)
	h.emitBucketNotification(bucket, "s3:ObjectCreated:Post", obj)
	h.triggerReplication(bucket, obj)
	if replacedPath != "" && replacedPath != storagePath {
		h.deleteStoredFile(replacedPath, "delete old object backing file after post", bucketName, key)
	}

	location := "/" + bucketName + "/" + key
	w.Header().Set("ETag", quoteETag(obj.ETag))
	w.Header().Set("Location", location)
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
	}
	setEncryptionWriteResponseHeaders(w, enc)
	for name, value := range cs {
		w.Header().Set(name, value)
	}

	if redirect := formFieldCI(fields, "success_action_redirect"); redirect != "" {
		if parsed, err := url.Parse(redirect); err == nil {
			q := parsed.Query()
			q.Set("bucket", bucketName)
			q.Set("key", key)
			q.Set("etag", quoteETag(obj.ETag))
			parsed.RawQuery = q.Encode()
			w.Header().Set("Location", parsed.String())
			w.WriteHeader(http.StatusSeeOther)
			return
		}
	}

	switch formFieldCI(fields, "success_action_status") {
	case "200":
		w.WriteHeader(http.StatusOK)
	case "201":
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusCreated)
		_ = xml.NewEncoder(w).Encode(postResponseXML{
			Location: location,
			Bucket:   bucketName,
			Key:      key,
			ETag:     quoteETag(obj.ETag),
		})
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *ObjectHandlers) authenticatePostPolicy(w http.ResponseWriter, r *http.Request, bucketName, resolvedKey string, fileSize int64, fields map[string]string) (auth.Principal, bool) {
	if p, ok := auth.PrincipalFromContext(r.Context()); ok && p.UserID != "" {
		return p, true
	}

	policyB64 := formFieldCI(fields, "policy")
	if policyB64 == "" {
		if formFieldCI(fields, "x-amz-signature") == "" && formFieldCI(fields, "signature") == "" {
			return auth.Principal{Anonymous: true}, true
		}
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Bucket POST must contain a policy field.")
		return auth.Principal{}, false
	}

	if h.SigV4Users == nil {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return auth.Principal{}, false
	}

	var accessKeyID string
	sigV4Sig := formFieldCI(fields, "x-amz-signature")
	sigV4Cred := formFieldCI(fields, "x-amz-credential")
	sigV2Key := formFieldCI(fields, "awsaccesskeyid")
	sigV2Sig := formFieldCI(fields, "signature")

	isV4 := sigV4Sig != "" || sigV4Cred != ""
	if isV4 {
		algo := formFieldCI(fields, "x-amz-algorithm")
		if algo != "AWS4-HMAC-SHA256" || sigV4Cred == "" || sigV4Sig == "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid POST policy authentication fields.")
			return auth.Principal{}, false
		}
		var err error
		accessKeyID, _, _, _, err = auth.ParseSigV4Credential(sigV4Cred)
		if err != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid X-Amz-Credential.")
			return auth.Principal{}, false
		}
	} else if sigV2Key != "" && sigV2Sig != "" && !h.DisableSigV2 {
		accessKeyID = sigV2Key
	} else {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Bucket POST must contain valid signature fields.")
		return auth.Principal{}, false
	}

	user, err := h.SigV4Users.GetBySigV4AccessKeyID(r.Context(), accessKeyID)
	if err != nil || !user.IsActive {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return auth.Principal{}, false
	}

	if isV4 {
		if !auth.VerifySigV4PostPolicy(user.SigV4SecretKey, sigV4Cred, policyB64, sigV4Sig) {
			WriteS3Error(w, r, http.StatusForbidden, codeSignatureDoesNotMatch, "The request signature we calculated does not match the signature you provided.")
			return auth.Principal{}, false
		}
	} else {
		if !auth.VerifySigV2PostPolicy(user.SigV4SecretKey, policyB64, sigV2Sig) {
			WriteS3Error(w, r, http.StatusForbidden, codeSignatureDoesNotMatch, "The request signature we calculated does not match the signature you provided.")
			return auth.Principal{}, false
		}
	}

	policyJSON, err := base64.StdEncoding.DecodeString(policyB64)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid base64 policy document.")
		return auth.Principal{}, false
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(policyJSON, &rawMap); err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid JSON policy document.")
		return auth.Principal{}, false
	}
	if _, hasExp := rawMap["expiration"]; !hasExp {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid Policy: missing expiration.")
		return auth.Principal{}, false
	}
	if _, hasCond := rawMap["conditions"]; !hasCond {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid Policy: missing conditions.")
		return auth.Principal{}, false
	}
	var doc postPolicyDocument
	if err := json.Unmarshal(policyJSON, &doc); err != nil || doc.Expiration == "" || doc.Conditions == nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid JSON policy document.")
		return auth.Principal{}, false
	}
	exp, err := time.Parse(time.RFC3339Nano, doc.Expiration)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid policy expiration.")
		return auth.Principal{}, false
	}
	if h.now().After(exp) {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Invalid according to Policy: Policy expired.")
		return auth.Principal{}, false
	}

	if status, code, msg, ok := validatePostPolicyConditions(doc.Conditions, bucketName, resolvedKey, fileSize, fields); !ok {
		WriteS3Error(w, r, status, code, msg)
		return auth.Principal{}, false
	}

	return auth.Principal{
		UserID:      user.ID,
		DisplayName: user.DisplayName,
		AccessKeyID: user.SigV4AccessKeyID,
		Role:        user.Role,
	}, true
}

func validatePostPolicyConditions(conditions []json.RawMessage, bucketName, resolvedKey string, fileSize int64, fields map[string]string) (int, string, string, bool) {
	lookup := make(map[string]string, len(fields)+2)
	for k, v := range fields {
		lookup[strings.ToLower(k)] = v
	}
	lookup["bucket"] = bucketName
	lookup["key"] = resolvedKey

	covered := map[string]bool{
		"awsaccesskeyid":  true,
		"signature":       true,
		"policy":          true,
		"x-amz-signature": true,
		"file":            true,
	}

	for _, raw := range conditions {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '{' {
			var obj map[string]string
			if err := json.Unmarshal(trimmed, &obj); err != nil || len(obj) != 1 {
				return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: malformed condition object.", false
			}
			for field, want := range obj {
				lowerField := strings.ToLower(field)
				covered[lowerField] = true
				if lookup[lowerField] != want {
					return http.StatusForbidden, codeAccessDenied, fmt.Sprintf("Invalid according to Policy: Policy Condition failed: [\"eq\", \"$%s\", %q]", field, want), false
				}
			}
			continue
		}
		if trimmed[0] == '[' {
			var arr []json.RawMessage
			if err := json.Unmarshal(trimmed, &arr); err != nil || len(arr) != 3 {
				return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: malformed condition array.", false
			}
			var op string
			if err := json.Unmarshal(arr[0], &op); err != nil {
				return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: malformed condition operator.", false
			}
			switch op {
			case "content-length-range":
				var minLen, maxLen int64
				if err := json.Unmarshal(arr[1], &minLen); err != nil {
					return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: invalid content-length-range min.", false
				}
				if err := json.Unmarshal(arr[2], &maxLen); err != nil {
					return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: invalid content-length-range max.", false
				}
				if fileSize < minLen {
					return http.StatusBadRequest, codeEntityTooSmall, messageEntityTooSmall, false
				}
				if fileSize > maxLen {
					return http.StatusBadRequest, codeEntityTooLarge, "Your proposed upload exceeds the maximum allowed size.", false
				}
			case "eq", "starts-with":
				var fieldRef, want string
				if err := json.Unmarshal(arr[1], &fieldRef); err != nil || !strings.HasPrefix(fieldRef, "$") {
					return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: condition field must start with $.", false
				}
				if err := json.Unmarshal(arr[2], &want); err != nil {
					return http.StatusBadRequest, codeInvalidPolicyDocument, "Invalid according to Policy: condition value must be string.", false
				}
				lowerField := strings.ToLower(strings.TrimPrefix(fieldRef, "$"))
				covered[lowerField] = true
				actual := lookup[lowerField]
				if op == "eq" && actual != want {
					return http.StatusForbidden, codeAccessDenied, fmt.Sprintf("Invalid according to Policy: Policy Condition failed: [\"eq\", %q, %q]", fieldRef, want), false
				}
				if op == "starts-with" && !strings.HasPrefix(actual, want) {
					return http.StatusForbidden, codeAccessDenied, fmt.Sprintf("Invalid according to Policy: Policy Condition failed: [\"starts-with\", %q, %q]", fieldRef, want), false
				}
			default:
				return http.StatusBadRequest, codeInvalidPolicyDocument, fmt.Sprintf("Invalid according to Policy: unknown operator %q.", op), false
			}
		}
	}

	// AWS S3 requires every non-ignored form field to appear in the policy.
	for k := range fields {
		lower := strings.ToLower(k)
		if strings.HasPrefix(lower, "x-ignore-") || covered[lower] {
			continue
		}
		return http.StatusForbidden, codeAccessDenied, fmt.Sprintf("Invalid according to Policy: Extra input fields: %s", k), false
	}
	return 0, "", "", true
}

func formFieldCI(fields map[string]string, name string) string {
	for k, v := range fields {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}
