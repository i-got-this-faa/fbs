package lifecycle

import (
	"strings"
	"testing"
	"time"
)

const sampleRule = `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ID>logs</ID><Filter><Prefix>logs/</Prefix></Filter><Status>Enabled</Status><Transition><Days>30</Days><StorageClass>STANDARD_IA</StorageClass></Transition></Rule></LifecycleConfiguration>`

func TestPrefixAndAge(t *testing.T) {
	r, e := Parse([]byte(sampleRule))
	if e != nil {
		t.Fatal(e)
	}
	modified := time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)
	due := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if !r.Eligible("logs/a", 131072, modified, due) || r.Eligible("logs/a", 131072, modified, due.Add(-1)) || r.Eligible("other/a", 131072, modified, due) || r.Eligible("logs/a", 131071, modified, due) {
		t.Fatal("incorrect transition eligibility")
	}
	for _, body := range []string{strings.Replace(sampleRule, "<Prefix>logs/</Prefix>", "<Tag><Key>a</Key></Tag>", 1), strings.Replace(sampleRule, "STANDARD_IA", "DEEP_ARCHIVE", 1), strings.Replace(sampleRule, "</Rule>", "<Expiration><Days>60</Days></Expiration></Rule>", 1), sampleRule + sampleRule} {
		if _, e := Parse([]byte(body)); e == nil {
			t.Fatalf("unsupported rule accepted: %s", body)
		}
	}
}
