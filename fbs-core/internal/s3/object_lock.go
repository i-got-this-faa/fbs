package s3

import (
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"time"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type objectLockConfigurationXML struct {
	XMLName           xml.Name           `xml:"ObjectLockConfiguration"`
	Xmlns             string             `xml:"xmlns,attr,omitempty"`
	ObjectLockEnabled string             `xml:"ObjectLockEnabled"`
	Rule              *objectLockRuleXML `xml:"Rule,omitempty"`
}

type objectLockRuleXML struct {
	DefaultRetention *defaultRetentionXML `xml:"DefaultRetention,omitempty"`
}

type defaultRetentionXML struct {
	Mode  string `xml:"Mode"`
	Days  *int   `xml:"Days,omitempty"`
	Years *int   `xml:"Years,omitempty"`
}

type objectRetentionXML struct {
	XMLName         xml.Name `xml:"Retention"`
	Xmlns           string   `xml:"xmlns,attr,omitempty"`
	Mode            string   `xml:"Mode,omitempty"`
	RetainUntilDate string   `xml:"RetainUntilDate,omitempty"`
}

type objectLegalHoldXML struct {
	XMLName xml.Name `xml:"LegalHold"`
	Xmlns   string   `xml:"xmlns,attr,omitempty"`
	Status  string   `xml:"Status"`
}

type objectLockHeaders struct {
	retentionMode   string
	retainUntilDate string
	legalHoldStatus string
}

func (h *ObjectHandlers) parseObjectLockWriteHeaders(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket) (objectLockHeaders, bool) {
	mode := strings.TrimSpace(r.Header.Get("x-amz-object-lock-mode"))
	untilRaw := strings.TrimSpace(r.Header.Get("x-amz-object-lock-retain-until-date"))
	hold := strings.TrimSpace(r.Header.Get("x-amz-object-lock-legal-hold"))

	if mode == "" && untilRaw == "" && hold == "" {
		if bucket != nil && bucket.ObjectLockEnabled && bucket.ObjectLockDefaultMode != "" {
			until := h.now().AddDate(bucket.ObjectLockDefaultYears, 0, bucket.ObjectLockDefaultDays).UTC()
			return objectLockHeaders{
				retentionMode:   bucket.ObjectLockDefaultMode,
				retainUntilDate: until.Format(time.RFC3339Nano),
			}, true
		}
		return objectLockHeaders{}, true
	}

	if bucket == nil || !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Bucket is missing Object Lock Configuration")
		return objectLockHeaders{}, false
	}

	var out objectLockHeaders
	if mode != "" || untilRaw != "" {
		if mode == "" || untilRaw == "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "x-amz-object-lock-mode and x-amz-object-lock-retain-until-date must both be provided.")
			return objectLockHeaders{}, false
		}
		if mode != metadata.RetentionGovernance && mode != metadata.RetentionCompliance {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid x-amz-object-lock-mode value.")
			return objectLockHeaders{}, false
		}
		until, err := time.Parse(time.RFC3339Nano, untilRaw)
		if err != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid x-amz-object-lock-retain-until-date timestamp.")
			return objectLockHeaders{}, false
		}
		if !until.UTC().After(h.now()) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "The retain until date must be in the future!")
			return objectLockHeaders{}, false
		}
		out.retentionMode = mode
		out.retainUntilDate = until.UTC().Format(time.RFC3339Nano)
	} else if bucket.ObjectLockDefaultMode != "" {
		until := h.now().AddDate(bucket.ObjectLockDefaultYears, 0, bucket.ObjectLockDefaultDays).UTC()
		out.retentionMode = bucket.ObjectLockDefaultMode
		out.retainUntilDate = until.Format(time.RFC3339Nano)
	}

	if hold != "" {
		if hold != metadata.LegalHoldOn && hold != metadata.LegalHoldOff {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid x-amz-object-lock-legal-hold value.")
			return objectLockHeaders{}, false
		}
		out.legalHoldStatus = hold
	}
	return out, true
}

func (h *ObjectHandlers) GetObjectLockConfiguration(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketObjectLockConfiguration, "", "")
	if !ok {
		return
	}
	if !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusNotFound, codeObjectLockConfigurationNotFound, "Object Lock configuration does not exist for this bucket")
		return
	}
	resp := objectLockConfigurationXML{
		Xmlns:             "http://s3.amazonaws.com/doc/2006-03-01/",
		ObjectLockEnabled: "Enabled",
	}
	if bucket.ObjectLockDefaultMode != "" {
		dr := &defaultRetentionXML{Mode: bucket.ObjectLockDefaultMode}
		if bucket.ObjectLockDefaultDays > 0 {
			d := bucket.ObjectLockDefaultDays
			dr.Days = &d
		} else if bucket.ObjectLockDefaultYears > 0 {
			y := bucket.ObjectLockDefaultYears
			dr.Years = &y
		}
		resp.Rule = &objectLockRuleXML{DefaultRetention: dr}
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(resp)
}

func (h *ObjectHandlers) PutObjectLockConfiguration(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketObjectLockConfiguration, "", "")
	if !ok {
		return
	}
	payload, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc objectLockConfigurationXML
	if err := decodeXMLRequest(payload, &doc); err != nil || doc.XMLName.Local != "ObjectLockConfiguration" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	if doc.ObjectLockEnabled != "Enabled" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "ObjectLockEnabled must be Enabled.")
		return
	}
	if !bucket.ObjectLockEnabled && bucket.VersioningStatus != metadata.VersioningEnabled {
		WriteS3Error(w, r, http.StatusConflict, codeInvalidBucketState, "Versioning must be 'Enabled' on the bucket to apply a Object Lock configuration")
		return
	}

	var defaultMode string
	var defaultDays, defaultYears int
	if doc.Rule != nil && doc.Rule.DefaultRetention != nil {
		dr := doc.Rule.DefaultRetention
		if dr.Mode != metadata.RetentionGovernance && dr.Mode != metadata.RetentionCompliance {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "DefaultRetention Mode must be GOVERNANCE or COMPLIANCE.")
			return
		}
		hasDays := dr.Days != nil
		hasYears := dr.Years != nil
		if hasDays == hasYears {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "DefaultRetention must specify either Days or Years, not both.")
			return
		}
		if hasDays {
			if *dr.Days <= 0 {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRetentionPeriod, "Default retention period must be a positive integer value")
				return
			}
			defaultDays = *dr.Days
		} else {
			if *dr.Years <= 0 {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRetentionPeriod, "Default retention period must be a positive integer value")
				return
			}
			defaultYears = *dr.Years
		}
		defaultMode = dr.Mode
	}

	if err := h.Buckets.UpdateObjectLock(r.Context(), bucketName, true, defaultMode, defaultDays, defaultYears); err != nil {
		h.logError("update bucket object lock", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) GetObjectRetention(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetObject, key, "")
	if !ok {
		return
	}
	if !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Bucket is missing Object Lock Configuration")
		return
	}
	obj, ok := h.loadObjectVersionForSubresource(w, r, bucket, key)
	if !ok {
		return
	}
	if obj.RetentionMode == "" || obj.RetainUntilDate == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchObjectLockConfiguration, "The specified object does not have a ObjectLock configuration")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(objectRetentionXML{
		Xmlns:           "http://s3.amazonaws.com/doc/2006-03-01/",
		Mode:            obj.RetentionMode,
		RetainUntilDate: obj.RetainUntilDate,
	})
}

func (h *ObjectHandlers) PutObjectRetention(w http.ResponseWriter, r *http.Request) {
	if h.Versions == nil {
		h.NotImplemented(w, r)
		return
	}
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutObject, key, "")
	if !ok {
		return
	}
	if !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Bucket is missing Object Lock Configuration")
		return
	}
	obj, ok := h.loadObjectVersionForSubresource(w, r, bucket, key)
	if !ok {
		return
	}

	payload, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc objectRetentionXML
	if err := decodeXMLRequest(payload, &doc); err != nil || doc.XMLName.Local != "Retention" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}

	bypass := strings.EqualFold(strings.TrimSpace(r.Header.Get("x-amz-bypass-governance-retention")), "true")
	now := h.now()
	mode := strings.TrimSpace(doc.Mode)
	untilRaw := strings.TrimSpace(doc.RetainUntilDate)

	var existingUntil time.Time
	existingLocked := false
	if obj.RetentionMode != "" && obj.RetainUntilDate != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, obj.RetainUntilDate); err == nil && parsed.UTC().After(now) {
			existingUntil = parsed.UTC()
			existingLocked = true
		}
	}

	// Clearing retention with an empty <Retention/> body is allowed only for
	// GOVERNANCE retention when bypass is supplied (or if already expired).
	if mode == "" && untilRaw == "" {
		if existingLocked {
			if obj.RetentionMode == metadata.RetentionCompliance || !bypass {
				WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
				return
			}
		}
		if _, err := h.Versions.UpdateObjectRetention(r.Context(), bucketName, key, r.URL.Query().Get("versionId"), "", ""); err != nil {
			h.logError("clear object retention", err, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	if mode != metadata.RetentionGovernance && mode != metadata.RetentionCompliance {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "Retention Mode must be GOVERNANCE or COMPLIANCE.")
		return
	}
	newUntil, err := time.Parse(time.RFC3339Nano, untilRaw)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid RetainUntilDate.")
		return
	}
	newUntil = newUntil.UTC()
	if !newUntil.After(now) {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "The retain until date must be in the future!")
		return
	}

	if existingLocked {
		if obj.RetentionMode == metadata.RetentionCompliance {
			if mode != metadata.RetentionCompliance || newUntil.Before(existingUntil) {
				WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
				return
			}
		} else if obj.RetentionMode == metadata.RetentionGovernance {
			if newUntil.Before(existingUntil) && !bypass {
				WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
				return
			}
		}
	}

	if _, err := h.Versions.UpdateObjectRetention(r.Context(), bucketName, key, r.URL.Query().Get("versionId"), mode, newUntil.Format(time.RFC3339Nano)); err != nil {
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
			return
		}
		h.logError("update object retention", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) GetObjectLegalHold(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetObject, key, "")
	if !ok {
		return
	}
	if !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Bucket is missing Object Lock Configuration")
		return
	}
	obj, ok := h.loadObjectVersionForSubresource(w, r, bucket, key)
	if !ok {
		return
	}
	if obj.LegalHoldStatus == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchObjectLockConfiguration, "The specified object does not have a ObjectLock configuration")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(objectLegalHoldXML{
		Xmlns:  "http://s3.amazonaws.com/doc/2006-03-01/",
		Status: obj.LegalHoldStatus,
	})
}

func (h *ObjectHandlers) PutObjectLegalHold(w http.ResponseWriter, r *http.Request) {
	if h.Versions == nil {
		h.NotImplemented(w, r)
		return
	}
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutObject, key, "")
	if !ok {
		return
	}
	if !bucket.ObjectLockEnabled {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Bucket is missing Object Lock Configuration")
		return
	}
	if _, ok := h.loadObjectVersionForSubresource(w, r, bucket, key); !ok {
		return
	}
	payload, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc objectLegalHoldXML
	if err := decodeXMLRequest(payload, &doc); err != nil || doc.XMLName.Local != "LegalHold" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	if doc.Status != metadata.LegalHoldOn && doc.Status != metadata.LegalHoldOff {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "LegalHold Status must be ON or OFF.")
		return
	}
	if _, err := h.Versions.UpdateObjectLegalHold(r.Context(), bucketName, key, r.URL.Query().Get("versionId"), doc.Status); err != nil {
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
			return
		}
		h.logError("update object legal hold", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) loadObjectVersionForSubresource(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket, key string) (*metadata.Object, bool) {
	versionID := r.URL.Query().Get("versionId")
	var (
		obj *metadata.Object
		err error
	)
	if h.Versions != nil {
		obj, err = h.Versions.GetVersion(r.Context(), bucket.Name, key, versionID)
	} else {
		obj, err = h.Objects.GetByKey(r.Context(), bucket.Name, key)
	}
	if errors.Is(err, metadata.ErrObjectNotFound) {
		if versionID != "" {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchVersion, "The specified version does not exist.")
		} else {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		}
		return nil, false
	}
	if err != nil {
		h.logError("load object version for subresource", err, bucket.Name, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return nil, false
	}
	if obj.IsDeleteMarker {
		w.Header().Set("x-amz-delete-marker", "true")
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
		WriteS3Error(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "The specified method is not allowed against this resource.")
		return nil, false
	}
	return obj, true
}
