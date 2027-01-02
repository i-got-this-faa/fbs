package s3

import (
	"database/sql"
	"errors"
	"net/http"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/lifecycle"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

func (h *ObjectHandlers) bucketLifecycle(w http.ResponseWriter, r *http.Request) {
	if h.Lifecycle == nil {
		h.NotImplemented(w, r)
		return
	}
	bucket := chiBucketParam(r)
	action := iam.ActionPutLifecycleConfiguration
	if r.Method == http.MethodGet {
		action = iam.ActionGetLifecycleConfiguration
	}
	authorized, ok := h.loadBucketForAction(w, r, bucket, action, "", "")
	if !ok {
		return
	}
	var err error
	switch r.Method {
	case http.MethodPut:
		if v := r.Header.Get("x-amz-transition-default-minimum-object-size"); v != "" && v != "all_storage_classes_128K" {
			h.NotImplemented(w, r)
			return
		}
		var raw []byte
		raw, err = httpapi.ReadBody(w, r, 256<<10)
		if err != nil {
			WriteS3Error(w, r, 400, codeInvalidRequest, messageInvalidRequest)
			return
		}
		pipeline, e := newChecksumPipeline(r)
		if e != nil {
			WriteS3Error(w, r, 400, codeInvalidDigest, messageInvalidDigest)
			return
		}
		if len(pipeline.checks) == 0 {
			WriteS3Error(w, r, 400, codeInvalidRequest, "A request body checksum is required.")
			return
		}
		_, _ = pipeline.writer.Write(raw)
		if pipeline.Validate() != nil {
			WriteS3Error(w, r, 400, codeBadDigest, messageBadDigest)
			return
		}
		cfg, e := lifecycle.ParseConfiguration(raw)
		if e != nil {
			if errors.Is(e, lifecycle.ErrUnsupported) {
				WriteS3Error(w, r, 400, codeInvalidArgument, e.Error())
			} else {
				WriteS3Error(w, r, 400, codeMalformedXML, messageMalformedXML)
			}
			return
		}
		for _, rule := range cfg.Rules {
			for _, tr := range rule.Transitions {
				if !h.transitionAvailable(tr.StorageClass) {
					WriteS3Error(w, r, 400, codeInvalidRequest, "The requested storage transition target is not configured.")
					return
				}
			}
			for _, ntr := range rule.NoncurrentVersionTransitions {
				if !h.transitionAvailable(ntr.StorageClass) {
					WriteS3Error(w, r, 400, codeInvalidRequest, "The requested storage transition target is not configured.")
					return
				}
			}
		}
		err = h.Lifecycle.Put(r.Context(), authorized, raw)
	case http.MethodGet:
		var raw []byte
		raw, err = h.Lifecycle.Get(r.Context(), authorized)
		if errors.Is(err, sql.ErrNoRows) {
			WriteS3Error(w, r, 404, "NoSuchLifecycleConfiguration", "No lifecycle configuration exists for this bucket.")
			return
		}
		if err == nil {
			w.Header().Set("Content-Type", "application/xml")
			w.Header().Set("x-amz-transition-default-minimum-object-size", "all_storage_classes_128K")
			_, _ = w.Write(raw)
			return
		}
	case http.MethodDelete:
		err = h.Lifecycle.Delete(r.Context(), authorized)
	}
	if errors.Is(err, metadata.ErrBucketNotFound) {
		WriteS3Error(w, r, 404, codeNoSuchBucket, messageNoSuchBucket)
		return
	}
	if err != nil {
		h.logError("bucket lifecycle configuration", err, bucket, "", "")
		WriteS3Error(w, r, 500, codeInternalError, messageInternalError)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
	}
}
