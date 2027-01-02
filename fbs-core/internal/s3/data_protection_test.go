package s3

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBucketVersioningLifecycleAndDeleteMarkers(t *testing.T) {
	env := newObjectTestEnv(t)

	// Unversioned bucket returns empty VersioningConfiguration.
	r := env.do(t, http.MethodGet, "/"+env.bucket+"?versioning", "", nil)
	if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "<Status>") {
		t.Fatalf("initial GET versioning: %d %s", r.Code, r.Body.String())
	}

	// Put legacy object before enabling versioning.
	putLegacy := env.do(t, http.MethodPut, "/"+env.bucket+"/doc.txt", "legacy", nil)
	if putLegacy.Code != http.StatusOK || putLegacy.Header().Get("x-amz-version-id") != "" {
		t.Fatalf("unversioned PUT: %d vid=%q", putLegacy.Code, putLegacy.Header().Get("x-amz-version-id"))
	}

	// Enable versioning.
	r = env.do(t, http.MethodPut, "/"+env.bucket+"?versioning", `<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("PUT versioning Enabled: %d %s", r.Code, r.Body.String())
	}
	r = env.do(t, http.MethodGet, "/"+env.bucket+"?versioning", "", nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<Status>Enabled</Status>") {
		t.Fatalf("GET versioning Enabled: %d %s", r.Code, r.Body.String())
	}

	// Upload v1 and v2.
	p1 := env.do(t, http.MethodPut, "/"+env.bucket+"/doc.txt", "version-1", nil)
	v1 := p1.Header().Get("x-amz-version-id")
	if p1.Code != http.StatusOK || v1 == "" || v1 == "null" {
		t.Fatalf("PUT v1: %d vid=%q", p1.Code, v1)
	}
	p2 := env.do(t, http.MethodPut, "/"+env.bucket+"/doc.txt", "version-2", nil)
	v2 := p2.Header().Get("x-amz-version-id")
	if p2.Code != http.StatusOK || v2 == "" || v2 == v1 {
		t.Fatalf("PUT v2: %d vid=%q", p2.Code, v2)
	}

	// Default GET returns v2; GET with versionId returns v1 and legacy null.
	gCur := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt", "", nil)
	if gCur.Code != http.StatusOK || gCur.Body.String() != "version-2" || gCur.Header().Get("x-amz-version-id") != v2 {
		t.Fatalf("GET latest: %d body=%q vid=%q", gCur.Code, gCur.Body.String(), gCur.Header().Get("x-amz-version-id"))
	}
	g1 := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt?versionId="+v1, "", nil)
	if g1.Code != http.StatusOK || g1.Body.String() != "version-1" || g1.Header().Get("x-amz-version-id") != v1 {
		t.Fatalf("GET v1: %d body=%q", g1.Code, g1.Body.String())
	}
	gNull := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt?versionId=null", "", nil)
	if gNull.Code != http.StatusOK || gNull.Body.String() != "legacy" {
		t.Fatalf("GET null version: %d body=%q", gNull.Code, gNull.Body.String())
	}

	// Copy from a specific older versionId.
	cp := env.do(t, http.MethodPut, "/"+env.bucket+"/copied.txt", "", map[string]string{
		"x-amz-copy-source": "/" + env.bucket + "/doc.txt?versionId=" + v1,
	})
	if cp.Code != http.StatusOK || cp.Header().Get("x-amz-copy-source-version-id") != v1 {
		t.Fatalf("COPY v1: %d headers=%v body=%s", cp.Code, cp.Header(), cp.Body.String())
	}
	if got := env.do(t, http.MethodGet, "/"+env.bucket+"/copied.txt", "", nil); got.Body.String() != "version-1" {
		t.Fatalf("copied body = %q, want version-1", got.Body.String())
	}

	// Delete without versionId inserts a delete marker.
	del := env.do(t, http.MethodDelete, "/"+env.bucket+"/doc.txt", "", nil)
	dmID := del.Header().Get("x-amz-version-id")
	if del.Code != http.StatusNoContent || del.Header().Get("x-amz-delete-marker") != "true" || dmID == "" {
		t.Fatalf("DELETE marker: %d headers=%v", del.Code, del.Header())
	}

	// GET without versionId returns 404 with x-amz-delete-marker: true; GET delete marker by versionId returns 405.
	gDel := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt", "", nil)
	if gDel.Code != http.StatusNotFound || gDel.Header().Get("x-amz-delete-marker") != "true" {
		t.Fatalf("GET after delete marker: %d headers=%v", gDel.Code, gDel.Header())
	}
	gDM := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt?versionId="+dmID, "", nil)
	if gDM.Code != http.StatusMethodNotAllowed || gDM.Header().Get("x-amz-delete-marker") != "true" {
		t.Fatalf("GET delete marker versionId: %d headers=%v", gDM.Code, gDM.Header())
	}

	// ListObjectVersions with delimiter lists versions, delete markers, and common prefixes.
	env.mustPut(t, "dir/sub.txt", "sub")
	lv := env.do(t, http.MethodGet, "/"+env.bucket+"?versions&delimiter=/", "", nil)
	if lv.Code != http.StatusOK {
		t.Fatalf("ListObjectVersions: %d %s", lv.Code, lv.Body.String())
	}
	var parsed ListVersionsResult
	if err := xml.Unmarshal(lv.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.DeleteMarker) != 1 || parsed.DeleteMarker[0].VersionID != dmID || !parsed.DeleteMarker[0].IsLatest {
		t.Fatalf("DeleteMarkers = %+v", parsed.DeleteMarker)
	}
	if len(parsed.CommonPrefixes) != 1 || parsed.CommonPrefixes[0].Prefix != "dir/" {
		t.Fatalf("CommonPrefixes = %+v, want [dir/]", parsed.CommonPrefixes)
	}

	// Removing the delete marker restores v2 as latest.
	delDM := env.do(t, http.MethodDelete, "/"+env.bucket+"/doc.txt?versionId="+dmID, "", nil)
	if delDM.Code != http.StatusNoContent || delDM.Header().Get("x-amz-delete-marker") != "true" {
		t.Fatalf("DELETE delete marker: %d headers=%v", delDM.Code, delDM.Header())
	}
	restored := env.do(t, http.MethodGet, "/"+env.bucket+"/doc.txt", "", nil)
	if restored.Code != http.StatusOK || restored.Body.String() != "version-2" {
		t.Fatalf("GET after removing delete marker: %d body=%q", restored.Code, restored.Body.String())
	}

	// DeleteBucket fails with 409 BucketNotEmpty while versions exist.
	db := env.do(t, http.MethodDelete, "/"+env.bucket, "", nil)
	if db.Code != http.StatusConflict {
		t.Fatalf("DELETE non-empty versioned bucket: %d", db.Code)
	}
}

func TestBucketAndObjectTagging(t *testing.T) {
	env := newObjectTestEnv(t)

	// Bucket tagging starts as 404 NoSuchTagSet.
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?tagging", "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "NoSuchTagSet") {
		t.Fatalf("initial GET bucket tagging: %d %s", r.Code, r.Body.String())
	}

	bucketTags := `<Tagging><TagSet><Tag><Key>team</Key><Value>storage</Value></Tag><Tag><Key>env</Key><Value>prod</Value></Tag></TagSet></Tagging>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?tagging", bucketTags, nil); r.Code != http.StatusNoContent {
		t.Fatalf("PUT bucket tagging: %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?tagging", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<Key>team</Key><Value>storage</Value>") {
		t.Fatalf("GET bucket tagging: %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodDelete, "/"+env.bucket+"?tagging", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE bucket tagging: %d", r.Code)
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?tagging", "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("GET deleted bucket tagging: %d", r.Code)
	}

	// PutObject with x-amz-tagging header.
	putResp := env.do(t, http.MethodPut, "/"+env.bucket+"/tagged.txt", "hi", map[string]string{
		"x-amz-tagging": "env=dev&owner=radhey",
	})
	if putResp.Code != http.StatusOK {
		t.Fatalf("PUT with x-amz-tagging: %d %s", putResp.Code, putResp.Body.String())
	}
	headResp := env.do(t, http.MethodHead, "/"+env.bucket+"/tagged.txt", "", nil)
	if headResp.Code != http.StatusOK || headResp.Header().Get("x-amz-tagging-count") != "2" {
		t.Fatalf("HEAD tagging count = %q, want 2", headResp.Header().Get("x-amz-tagging-count"))
	}
	getTags := env.do(t, http.MethodGet, "/"+env.bucket+"/tagged.txt?tagging", "", nil)
	if getTags.Code != http.StatusOK || !strings.Contains(getTags.Body.String(), "<Key>owner</Key><Value>radhey</Value>") {
		t.Fatalf("GET object tagging: %d %s", getTags.Code, getTags.Body.String())
	}

	// Replace tags via PUT ?tagging; reject >10 tags and duplicate keys.
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"/tagged.txt?tagging", `<Tagging><TagSet><Tag><Key>k</Key><Value>1</Value></Tag><Tag><Key>k</Key><Value>2</Value></Tag></TagSet></Tagging>`, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("duplicate tag keys status = %d, want 400", r.Code)
	}
	var eleven strings.Builder
	eleven.WriteString(`<Tagging><TagSet>`)
	for i := range 11 {
		eleven.WriteString(`<Tag><Key>k` + string(rune('a'+i)) + `</Key><Value>v</Value></Tag>`)
	}
	eleven.WriteString(`</TagSet></Tagging>`)
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"/tagged.txt?tagging", eleven.String(), nil); r.Code != http.StatusBadRequest {
		t.Fatalf("11 object tags status = %d, want 400", r.Code)
	}

	// Delete object tags and verify empty TagSet (200 OK per AWS S3).
	if r := env.do(t, http.MethodDelete, "/"+env.bucket+"/tagged.txt?tagging", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE object tagging: %d", r.Code)
	}
	emptyTags := env.do(t, http.MethodGet, "/"+env.bucket+"/tagged.txt?tagging", "", nil)
	if emptyTags.Code != http.StatusOK || strings.Contains(emptyTags.Body.String(), "<Tag>") {
		t.Fatalf("GET empty object tagging: %d %s", emptyTags.Code, emptyTags.Body.String())
	}
}

func TestObjectLockGovernanceComplianceAndLegalHold(t *testing.T) {
	env := newObjectTestEnv(t)

	// Create bucket with Object Lock enabled (automatically enables versioning).
	cr := env.do(t, http.MethodPut, "/worm-bucket", "", map[string]string{
		"x-amz-bucket-object-lock-enabled": "true",
	})
	if cr.Code != http.StatusOK {
		t.Fatalf("create worm bucket: %d %s", cr.Code, cr.Body.String())
	}

	// Suspending versioning on an Object Lock bucket must fail with 409 InvalidBucketState.
	susp := env.do(t, http.MethodPut, "/worm-bucket?versioning", `<VersioningConfiguration><Status>Suspended</Status></VersioningConfiguration>`, nil)
	if susp.Code != http.StatusConflict || !strings.Contains(susp.Body.String(), "InvalidBucketState") {
		t.Fatalf("suspend versioning on lock bucket: %d %s", susp.Code, susp.Body.String())
	}

	// Configure bucket default GOVERNANCE retention of 5 days.
	lockCfg := `<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>GOVERNANCE</Mode><Days>5</Days></DefaultRetention></Rule></ObjectLockConfiguration>`
	if r := env.do(t, http.MethodPut, "/worm-bucket?object-lock", lockCfg, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT object-lock config: %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodGet, "/worm-bucket?object-lock", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<Days>5</Days>") {
		t.Fatalf("GET object-lock config: %d %s", r.Code, r.Body.String())
	}

	// Put object inherits default GOVERNANCE retention.
	putGov := env.do(t, http.MethodPut, "/worm-bucket/gov.txt", "protected", nil)
	govVID := putGov.Header().Get("x-amz-version-id")
	if putGov.Code != http.StatusOK || govVID == "" {
		t.Fatalf("PUT gov.txt: %d", putGov.Code)
	}
	headGov := env.do(t, http.MethodHead, "/worm-bucket/gov.txt", "", nil)
	if headGov.Header().Get("x-amz-object-lock-mode") != "GOVERNANCE" {
		t.Fatalf("HEAD lock mode = %q, want GOVERNANCE", headGov.Header().Get("x-amz-object-lock-mode"))
	}

	// Permanent version delete without bypass is blocked (403); with bypass succeeds (204).
	blocked := env.do(t, http.MethodDelete, "/worm-bucket/gov.txt?versionId="+govVID, "", nil)
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("DELETE locked GOVERNANCE without bypass: %d, want 403", blocked.Code)
	}
	bypassed := env.do(t, http.MethodDelete, "/worm-bucket/gov.txt?versionId="+govVID, "", map[string]string{
		"x-amz-bypass-governance-retention": "true",
	})
	if bypassed.Code != http.StatusNoContent {
		t.Fatalf("DELETE locked GOVERNANCE with bypass: %d %s", bypassed.Code, bypassed.Body.String())
	}

	// Put object with COMPLIANCE retention; neither normal delete nor bypass nor shortening works.
	future := env.now.Add(48 * time.Hour).UTC().Format(time.RFC3339)
	putComp := env.do(t, http.MethodPut, "/worm-bucket/comp.txt", "immutable", map[string]string{
		"x-amz-object-lock-mode":              "COMPLIANCE",
		"x-amz-object-lock-retain-until-date": future,
	})
	compVID := putComp.Header().Get("x-amz-version-id")
	if putComp.Code != http.StatusOK {
		t.Fatalf("PUT comp.txt: %d %s", putComp.Code, putComp.Body.String())
	}
	if r := env.do(t, http.MethodDelete, "/worm-bucket/comp.txt?versionId="+compVID, "", map[string]string{"x-amz-bypass-governance-retention": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("DELETE COMPLIANCE with bypass: %d, want 403", r.Code)
	}
	shorter := env.now.Add(24 * time.Hour).UTC().Format(time.RFC3339)
	if r := env.do(t, http.MethodPut, "/worm-bucket/comp.txt?retention&versionId="+compVID, `<Retention><Mode>COMPLIANCE</Mode><RetainUntilDate>`+shorter+`</RetainUntilDate></Retention>`, map[string]string{"x-amz-bypass-governance-retention": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("shorten COMPLIANCE retention: %d, want 403", r.Code)
	}

	// Legal hold ON blocks delete even with bypass; OFF unblocks once governance bypassed.
	putHold := env.do(t, http.MethodPut, "/worm-bucket/hold.txt", "hold-me", map[string]string{
		"x-amz-object-lock-legal-hold": "ON",
	})
	holdVID := putHold.Header().Get("x-amz-version-id")
	if putHold.Code != http.StatusOK {
		t.Fatalf("PUT hold.txt: %d %s", putHold.Code, putHold.Body.String())
	}
	if r := env.do(t, http.MethodGet, "/worm-bucket/hold.txt?legal-hold&versionId="+holdVID, "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<Status>ON</Status>") {
		t.Fatalf("GET legal-hold: %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodDelete, "/worm-bucket/hold.txt?versionId="+holdVID, "", map[string]string{"x-amz-bypass-governance-retention": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("DELETE legal-hold ON: %d, want 403", r.Code)
	}
	if r := env.do(t, http.MethodPut, "/worm-bucket/hold.txt?legal-hold&versionId="+holdVID, `<LegalHold><Status>OFF</Status></LegalHold>`, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT legal-hold OFF: %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodDelete, "/worm-bucket/hold.txt?versionId="+holdVID, "", map[string]string{"x-amz-bypass-governance-retention": "true"}); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE after legal-hold OFF: %d %s", r.Code, r.Body.String())
	}

	// Batch DeleteObjects reports AccessDenied for locked COMPLIANCE version.
	batchBody := `<Delete><Object><Key>comp.txt</Key><VersionId>` + compVID + `</VersionId></Object></Delete>`
	sum := md5.Sum([]byte(batchBody))
	batchResp := env.do(t, http.MethodPost, "/worm-bucket?delete", batchBody, map[string]string{
		"Content-MD5": base64.StdEncoding.EncodeToString(sum[:]),
	})
	if batchResp.Code != http.StatusOK || !strings.Contains(batchResp.Body.String(), "<Code>AccessDenied</Code>") {
		t.Fatalf("batch delete locked object: %d %s", batchResp.Code, batchResp.Body.String())
	}
}

func TestFullLifecycleExpirationNoncurrentAndAbortMultipart(t *testing.T) {
	env := newObjectTestEnv(t)
	ctx := context.Background()

	// Enable versioning so we can test noncurrent expiration + current expiration + multipart abort.
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?versioning", `<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`, nil); r.Code != http.StatusOK {
		t.Fatalf("enable versioning: %d", r.Code)
	}

	// Put two versions of logs/a with tag env=tmp and one logs/keep with tag env=keep.
	r1 := env.do(t, http.MethodPut, "/"+env.bucket+"/logs/a", "old-v1", map[string]string{"x-amz-tagging": "env=tmp"})
	r2 := env.do(t, http.MethodPut, "/"+env.bucket+"/logs/a", "new-v2", map[string]string{"x-amz-tagging": "env=tmp"})
	r3 := env.do(t, http.MethodPut, "/"+env.bucket+"/logs/keep", "stay", map[string]string{"x-amz-tagging": "env=keep"})
	if r1.Code != 200 || r2.Code != 200 || r3.Code != 200 {
		t.Fatalf("puts failed: %d %d %d", r1.Code, r2.Code, r3.Code)
	}

	// Start an incomplete multipart upload under uploads/.
	initMP := env.do(t, http.MethodPost, "/"+env.bucket+"/uploads/stale.bin?uploads", "", nil)
	if initMP.Code != http.StatusOK {
		t.Fatalf("init multipart: %d", initMP.Code)
	}

	// Configure multi-rule lifecycle without needing NAS transitions.
	env.handlers.OnlineTransitions = false
	lcXML := `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
		<Rule>
			<ID>expire-tmp</ID>
			<Filter><And><Prefix>logs/</Prefix><Tag><Key>env</Key><Value>tmp</Value></Tag></And></Filter>
			<Status>Enabled</Status>
			<Expiration><Days>5</Days></Expiration>
			<NoncurrentVersionExpiration><NoncurrentDays>2</NoncurrentDays></NoncurrentVersionExpiration>
		</Rule>
		<Rule>
			<ID>abort-mp</ID>
			<Filter><Prefix>uploads/</Prefix></Filter>
			<Status>Enabled</Status>
			<AbortIncompleteMultipartUpload><DaysAfterInitiation>1</DaysAfterInitiation></AbortIncompleteMultipartUpload>
		</Rule>
	</LifecycleConfiguration>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?lifecycle", lcXML, map[string]string{"Content-MD5": base64MD5(lcXML)}); r.Code != http.StatusOK {
		t.Fatalf("PUT lifecycle: %d %s", r.Code, r.Body.String())
	}

	// Run lifecycle 10 days in the future.
	if err := env.handlers.transitionPass(ctx, env.storage, env.now.AddDate(0, 0, 10)); err != nil {
		t.Fatalf("transitionPass: %v", err)
	}

	// logs/a should now be expired (delete marker), old-v1 permanently deleted, logs/keep intact.
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"/logs/a", "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("logs/a after expiration: %d, want 404", r.Code)
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"/logs/a?versionId="+r1.Header().Get("x-amz-version-id"), "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("noncurrent v1 after expiration: %d, want 404", r.Code)
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"/logs/keep", "", nil); r.Code != http.StatusOK || r.Body.String() != "stay" {
		t.Fatalf("logs/keep should remain: %d %q", r.Code, r.Body.String())
	}

	// Incomplete multipart upload should have been aborted.
	uploads, _, _, _, err := env.multipartUploads.ListByBucket(ctx, env.bucket, "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(uploads) != 0 {
		t.Fatalf("expected stale multipart upload to be aborted, got %d", len(uploads))
	}
}
