package s3

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

const maxDeleteObjects = 1000
const unsignedPayloadHash = "UNSIGNED-PAYLOAD"

type deleteObjectsRequest struct {
	XMLName xml.Name              `xml:"Delete"`
	Quiet   bool                  `xml:"Quiet"`
	Objects []deleteObjectRequest `xml:"Object"`
}

type deleteObjectRequest struct {
	Key       string `xml:"Key"`
	VersionID string `xml:"VersionId,omitempty"`
	ETag      string `xml:"ETag,omitempty"`
}

type deleteObjectsResult struct {
	XMLName xml.Name             `xml:"DeleteResult"`
	Xmlns   string               `xml:"xmlns,attr"`
	Deleted []deletedObjectEntry `xml:"Deleted,omitempty"`
	Errors  []deleteObjectError  `xml:"Error,omitempty"`
}

type deletedObjectEntry struct {
	Key                   string `xml:"Key"`
	VersionID             string `xml:"VersionId,omitempty"`
	DeleteMarker          bool   `xml:"DeleteMarker,omitempty"`
	DeleteMarkerVersionID string `xml:"DeleteMarkerVersionId,omitempty"`
}

type deleteObjectError struct {
	Key       string `xml:"Key"`
	VersionID string `xml:"VersionId,omitempty"`
	Code      string `xml:"Code"`
	Message   string `xml:"Message"`
}

func (h *ObjectHandlers) DeleteObjects(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucket(w, r, bucketName)
	if !ok {
		return
	}
	// Deny callers with no relationship to the bucket before per-key auth.
	// Without this, strangers get 200 + AccessDenied errors and can tell the
	// bucket exists more cheaply than via other ops' 403 shape consistency.
	if !h.authorizeBucketRelationship(w, r, bucket) {
		return
	}

	req, err := parseDeleteObjectsRequest(w, r)
	if err != nil {
		status := http.StatusBadRequest
		code := codeMalformedXML
		message := messageMalformedXML
		switch {
		case errors.Is(err, errUnsignedDeleteDigest):
			status = http.StatusForbidden
			code = codeAccessDenied
			message = messageAccessDenied
		case errors.Is(err, errTooManyDeleteObjects), errors.Is(err, errMissingDeleteDigest):
			code = codeInvalidRequest
			message = messageInvalidRequest
		case errors.Is(err, errInvalidDigest):
			code = codeInvalidDigest
			message = messageInvalidDigest
		case errors.Is(err, errChecksumMismatch):
			code = codeBadDigest
			message = messageBadDigest
		}
		WriteS3Error(w, r, status, code, message)
		return
	}

	result := deleteObjectsResult{
		Xmlns:   "http://s3.amazonaws.com/doc/2006-03-01/",
		Deleted: make([]deletedObjectEntry, 0, len(req.Objects)),
		Errors:  make([]deleteObjectError, 0),
	}
	bypassGovernance := strings.EqualFold(strings.TrimSpace(r.Header.Get("x-amz-bypass-governance-retention")), "true")
	for _, requestedObject := range req.Objects {
		key := requestedObject.Key
		allowed, authErr := h.authorizeQuiet(r, iam.ActionDeleteObject, bucketName, key, bucket)
		if authErr != nil {
			h.logError("authorize delete object in batch", authErr, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		if !allowed {
			// Quiet mode suppresses <Deleted> entries only; per-key <Error>
			// entries must still be returned (AWS S3 multi-delete contract).
			result.Errors = append(result.Errors, deleteObjectError{
				Key:       key,
				VersionID: requestedObject.VersionID,
				Code:      codeAccessDenied,
				Message:   messageAccessDenied,
			})
			continue
		}

		if h.Versions != nil {
			res, delErr := h.Versions.DeleteObjectVersioned(r.Context(), bucket, key, requestedObject.VersionID, strings.TrimSpace(requestedObject.ETag), bypassGovernance, h.now())
			if errors.Is(delErr, metadata.ErrPreconditionFailed) {
				result.Errors = append(result.Errors, deleteObjectError{
					Key:       key,
					VersionID: requestedObject.VersionID,
					Code:      codePreconditionFailed,
					Message:   messagePreconditionFailed,
				})
				continue
			}
			if errors.Is(delErr, metadata.ErrObjectNotFound) {
				result.Errors = append(result.Errors, deleteObjectError{
					Key:       key,
					VersionID: requestedObject.VersionID,
					Code:      codeNoSuchKey,
					Message:   messageNoSuchKey,
				})
				continue
			}
			if errors.Is(delErr, metadata.ErrObjectLocked) {
				result.Errors = append(result.Errors, deleteObjectError{
					Key:       key,
					VersionID: requestedObject.VersionID,
					Code:      codeAccessDenied,
					Message:   "Access Denied because object is protected by Object Lock.",
				})
				continue
			}
			if delErr != nil {
				h.logError("delete object in batch", delErr, bucketName, key, "")
				WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
				return
			}
			if res.StoragePathToDelete != "" {
				h.deleteStoredFile(res.StoragePathToDelete, "delete object backing file in batch", bucketName, key)
			}
			if res.Existed && res.DeletedObject != nil {
				h.recordActivity(r, metadata.ActivityDeleteObject, bucketName, key, res.DeletedObject.Size, res.DeletedObject.ETag)
			}
			if !req.Quiet {
				entry := deletedObjectEntry{
					Key:       key,
					VersionID: requestedObject.VersionID,
				}
				if res.IsDeleteMarker {
					entry.DeleteMarker = true
					entry.DeleteMarkerVersionID = res.VersionID
				}
				result.Deleted = append(result.Deleted, entry)
			}
			continue
		}

		var (
			obj     *metadata.Object
			existed bool
			err     error
		)
		if ifMatch := strings.TrimSpace(requestedObject.ETag); ifMatch != "" {
			obj, existed, err = h.deleteObjectConditional(r, bucketName, key, ifMatch)
			if errors.Is(err, metadata.ErrPreconditionFailed) {
				result.Errors = append(result.Errors, deleteObjectError{
					Key:     key,
					Code:    codePreconditionFailed,
					Message: messagePreconditionFailed,
				})
				continue
			}
			if errors.Is(err, metadata.ErrObjectNotFound) {
				result.Errors = append(result.Errors, deleteObjectError{
					Key:     key,
					Code:    codeNoSuchKey,
					Message: messageNoSuchKey,
				})
				continue
			}
		} else {
			obj, existed, err = h.deleteObject(r, bucketName, key)
		}
		if err != nil {
			h.logError("delete object in batch", err, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		if existed {
			h.recordActivity(r, metadata.ActivityDeleteObject, bucketName, key, obj.Size, obj.ETag)
		}
		if !req.Quiet {
			result.Deleted = append(result.Deleted, deletedObjectEntry{Key: key})
		}
	}
	h.recordActivity(r, metadata.ActivityDeleteObjects, bucketName, "", int64(len(req.Objects)), "")

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(result)
}

var errTooManyDeleteObjects = errors.New("too many delete objects")
var errMissingDeleteDigest = errors.New("missing delete object digest")
var errUnsignedDeleteDigest = errors.New("unsigned delete object digest")

func parseDeleteObjectsRequest(w http.ResponseWriter, r *http.Request) (deleteObjectsRequest, error) {
	payload, err := httpapi.ReadBody(w, r, 2<<20)
	if err != nil {
		return deleteObjectsRequest{}, err
	}
	if len(strings.TrimSpace(string(payload))) == 0 {
		return deleteObjectsRequest{}, errors.New("empty delete request")
	}
	if err := verifyDeleteObjectsDigest(r, payload); err != nil {
		return deleteObjectsRequest{}, err
	}

	var req deleteObjectsRequest
	if err := decodeXMLRequest(payload, &req); err != nil {
		return deleteObjectsRequest{}, err
	}
	if req.XMLName.Local != "Delete" || len(req.Objects) == 0 {
		return deleteObjectsRequest{}, errors.New("invalid delete request")
	}
	if len(req.Objects) > maxDeleteObjects {
		return deleteObjectsRequest{}, errTooManyDeleteObjects
	}
	for _, object := range req.Objects {
		if object.Key == "" {
			return deleteObjectsRequest{}, errors.New("missing delete object key")
		}
	}

	return req, nil
}

func verifyDeleteObjectsDigest(r *http.Request, payload []byte) error {
	if value := r.Header.Get("Content-MD5"); value != "" {
		if !requestHasSignedHeader(r, "content-md5") {
			return errUnsignedDeleteDigest
		}
		expected, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(expected) != md5.Size {
			return errInvalidDigest
		}
		actual := md5.Sum(payload)
		if !bytes.Equal(expected, actual[:]) {
			return errChecksumMismatch
		}
		return nil
	}

	if value := r.Header.Get("X-Amz-Content-SHA256"); value != "" && value != unsignedPayloadHash {
		if !requestHasSignedHeader(r, "x-amz-content-sha256") {
			return errUnsignedDeleteDigest
		}
		expected, err := hex.DecodeString(value)
		if err != nil || len(expected) != sha256.Size {
			return errInvalidDigest
		}
		actual := sha256.Sum256(payload)
		if !bytes.Equal(expected, actual[:]) {
			return errChecksumMismatch
		}
		return nil
	}

	return errMissingDeleteDigest
}
