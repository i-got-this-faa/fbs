package s3

import (
	"encoding/xml"
	"fmt"
	"testing"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

func TestDestinationPlacement(t *testing.T) {
	env := newObjectTestEnv(t)
	do := func(method, path, body string, headers map[string]string) []byte {
		t.Helper()
		r := env.do(t, method, path, body, headers)
		if r.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body.String())
		}
		return r.Body.Bytes()
	}
	const target = "cold-bucket"
	do("PUT", "/"+target, "", map[string]string{"x-fbs-default-storage-class": "STANDARD_IA"})
	do("PUT", "/"+env.bucket+"/source", "abc", map[string]string{"x-amz-checksum-sha256": base64SHA256("abc")})
	for _, tt := range []struct{ key, suffix, expect string }{
		{"inherited", "", "STANDARD_IA"},
		{"override", "?x-amz-storage-class=STANDARD", "STANDARD"},
	} {
		do("PUT", "/"+target+"/"+tt.key+tt.suffix, "", map[string]string{"x-amz-copy-source": "/" + env.bucket + "/source"})
		obj, err := env.objects.GetByKey(t.Context(), target, tt.key)
		if err != nil || obj.StorageClass != tt.expect || obj.ChecksumSHA256 != base64SHA256("abc") {
			t.Fatalf("copy %s: %#v, %v", tt.key, obj, err)
		}
	}
	env.bucket = target
	var upload InitiateMultipartUploadResult
	if err := xml.Unmarshal(do("POST", "/"+target+"/multi?uploads", "", nil), &upload); err != nil {
		t.Fatal(err)
	}
	row, err := env.multipartUploads.GetByID(t.Context(), upload.UploadID)
	if err != nil || row.StorageClass != metadata.StorageClassStandardIA {
		t.Fatalf("init: %#v %v", row, err)
	}
	tag := env.mustUploadPart(t, upload.UploadID, "multi", 1, "abc")
	body := fmt.Sprintf("<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>%s</ETag></Part></CompleteMultipartUpload>", tag)
	do("POST", "/"+target+"/multi?uploadId="+upload.UploadID, body, nil)
	obj, err := env.objects.GetByKey(t.Context(), target, "multi")
	if err != nil || obj.StorageClass != metadata.StorageClassStandardIA {
		t.Fatalf("complete: %#v %v", obj, err)
	}
}
