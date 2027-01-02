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
	for _, body := range []string{
		strings.Replace(sampleRule, "<Prefix>logs/</Prefix>", "<Tag><Key>a</Key></Tag>", 1),
		strings.Replace(sampleRule, "STANDARD_IA", "DEEP_ARCHIVE", 1),
		sampleRule + sampleRule,
	} {
		if _, e := Parse([]byte(body)); e == nil {
			t.Fatalf("unsupported rule accepted: %s", body)
		}
	}
}

func TestParseConfigurationFullRules(t *testing.T) {
	xmlDoc := `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
		<Rule>
			<ID>expire-temp</ID>
			<Filter>
				<And>
					<Prefix>tmp/</Prefix>
					<Tag><Key>env</Key><Value>scratch</Value></Tag>
					<ObjectSizeGreaterThan>100</ObjectSizeGreaterThan>
				</And>
			</Filter>
			<Status>Enabled</Status>
			<Expiration><Days>7</Days></Expiration>
			<NoncurrentVersionExpiration><NoncurrentDays>30</NoncurrentDays><NewerNoncurrentVersions>2</NewerNoncurrentVersions></NoncurrentVersionExpiration>
			<AbortIncompleteMultipartUpload><DaysAfterInitiation>3</DaysAfterInitiation></AbortIncompleteMultipartUpload>
		</Rule>
		<Rule>
			<ID>clean-dm</ID>
			<Filter/>
			<Status>Enabled</Status>
			<Expiration><ExpiredObjectDeleteMarker>true</ExpiredObjectDeleteMarker></Expiration>
		</Rule>
	</LifecycleConfiguration>`

	cfg, err := ParseConfiguration([]byte(xmlDoc))
	if err != nil {
		t.Fatalf("ParseConfiguration: %v", err)
	}
	if len(cfg.Rules) != 2 {
		t.Fatalf("rules = %d, want 2", len(cfg.Rules))
	}
	r0 := cfg.Rules[0]
	if !r0.MatchesFilter("tmp/a", 200, map[string]string{"env": "scratch"}) {
		t.Fatal("expected rule 0 to match tmp/a")
	}
	if r0.MatchesFilter("tmp/a", 50, map[string]string{"env": "scratch"}) {
		t.Fatal("expected rule 0 size filter to reject 50")
	}
	if r0.MatchesFilter("tmp/a", 200, map[string]string{"env": "prod"}) {
		t.Fatal("expected rule 0 tag filter to reject prod")
	}
	if r0.NoncurrentVersionExpiration == nil || r0.NoncurrentVersionExpiration.NoncurrentDays != 30 || r0.NoncurrentVersionExpiration.NewerNoncurrentVersions != 2 {
		t.Fatalf("unexpected noncurrent expiration: %+v", r0.NoncurrentVersionExpiration)
	}
	if r0.AbortIncompleteMultipartDays != 3 {
		t.Fatalf("abort days = %d, want 3", r0.AbortIncompleteMultipartDays)
	}
	if cfg.Rules[1].Expiration == nil || !cfg.Rules[1].Expiration.ExpiredObjectDeleteMarker {
		t.Fatalf("expected ExpiredObjectDeleteMarker on rule 1")
	}
}
