package lifecycle

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const Namespace = "http://s3.amazonaws.com/doc/2006-03-01/"
const OnlineClass = "STANDARD_IA"
const ArchiveClass = "GLACIER"

var ErrUnsupported = errors.New("unsupported lifecycle rule")

// Rule keeps backward compatibility with single-transition callers while also
// representing the full S3 lifecycle rule surface.
type Rule struct {
	ID, Prefix, Status, Class string
	Days                      int

	Filter                        Filter
	Transitions                   []Transition
	Expiration                    *Expiration
	NoncurrentVersionExpiration   *NoncurrentVersionExpiration
	NoncurrentVersionTransitions  []NoncurrentVersionTransition
	AbortIncompleteMultipartDays  int
}

type Filter struct {
	Prefix                string
	Tags                  map[string]string
	ObjectSizeGreaterThan *int64
	ObjectSizeLessThan    *int64
}

type Transition struct {
	Days         int
	Date         *time.Time
	StorageClass string
}

type Expiration struct {
	Days                      int
	Date                      *time.Time
	ExpiredObjectDeleteMarker bool
}

type NoncurrentVersionExpiration struct {
	NoncurrentDays          int
	NewerNoncurrentVersions int
}

type NoncurrentVersionTransition struct {
	NoncurrentDays int
	StorageClass   string
}

type Configuration struct {
	Rules []Rule
}

// Eligible evaluates legacy single-transition eligibility (128 KiB floor for STANDARD_IA).
func (r Rule) Eligible(key string, size int64, modified, now time.Time) bool {
	if r.Status != "Enabled" {
		return false
	}
	if r.Class == OnlineClass && size < 128*1024 {
		return false
	}
	if !r.MatchesFilter(key, size, nil) {
		return false
	}
	return dueAtMidnight(modified, r.Days, now)
}

func (r Rule) MatchesFilter(key string, size int64, tags map[string]string) bool {
	if r.Filter.Prefix != "" && !strings.HasPrefix(key, r.Filter.Prefix) {
		return false
	}
	if r.Prefix != "" && !strings.HasPrefix(key, r.Prefix) {
		return false
	}
	if r.Filter.ObjectSizeGreaterThan != nil && size <= *r.Filter.ObjectSizeGreaterThan {
		return false
	}
	if r.Filter.ObjectSizeLessThan != nil && size >= *r.Filter.ObjectSizeLessThan {
		return false
	}
	for k, v := range r.Filter.Tags {
		if tags == nil || tags[k] != v {
			return false
		}
	}
	return true
}

func DueAfterDays(modified time.Time, days int, now time.Time) bool {
	return dueAtMidnight(modified, days, now)
}

func dueAtMidnight(modified time.Time, days int, now time.Time) bool {
	next := modified.UTC().AddDate(0, 0, days)
	y, m, d := next.Date()
	due := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if !next.Equal(due) {
		due = due.AddDate(0, 0, 1)
	}
	return !now.Before(due)
}

// Parse parses a single-rule transition configuration (legacy helper).
func Parse(body []byte) (Rule, error) {
	cfg, err := ParseConfiguration(body)
	if err != nil {
		return Rule{}, err
	}
	if len(cfg.Rules) != 1 {
		return Rule{}, ErrUnsupported
	}
	return cfg.Rules[0], nil
}

type xmlLifecycleConfiguration struct {
	XMLName xml.Name  `xml:"LifecycleConfiguration"`
	Rules   []xmlRule `xml:"Rule"`
}

type xmlRule struct {
	ID                             string                         `xml:"ID"`
	Prefix                         *string                        `xml:"Prefix"`
	Filter                         *xmlFilter                     `xml:"Filter"`
	Status                         string                         `xml:"Status"`
	Transitions                    []xmlTransition                `xml:"Transition"`
	Expiration                     *xmlExpiration                 `xml:"Expiration"`
	NoncurrentVersionExpiration    *xmlNoncurrentExpiration       `xml:"NoncurrentVersionExpiration"`
	NoncurrentVersionTransitions   []xmlNoncurrentTransition      `xml:"NoncurrentVersionTransition"`
	AbortIncompleteMultipartUpload *xmlAbortIncompleteMultipart   `xml:"AbortIncompleteMultipartUpload"`
}

type xmlFilter struct {
	Prefix                string  `xml:"Prefix"`
	Tag                   *xmlTag `xml:"Tag"`
	ObjectSizeGreaterThan *int64  `xml:"ObjectSizeGreaterThan"`
	ObjectSizeLessThan    *int64  `xml:"ObjectSizeLessThan"`
	And                   *xmlAnd `xml:"And"`
}

type xmlAnd struct {
	Prefix                string   `xml:"Prefix"`
	Tags                  []xmlTag `xml:"Tag"`
	ObjectSizeGreaterThan *int64   `xml:"ObjectSizeGreaterThan"`
	ObjectSizeLessThan    *int64   `xml:"ObjectSizeLessThan"`
}

type xmlTag struct {
	Key      string  `xml:"Key"`
	Value    *string `xml:"Value"`
}

type xmlTransition struct {
	Days         *int   `xml:"Days"`
	Date         string `xml:"Date"`
	StorageClass string `xml:"StorageClass"`
}

type xmlExpiration struct {
	Days                      *int   `xml:"Days"`
	Date                      string `xml:"Date"`
	ExpiredObjectDeleteMarker *bool  `xml:"ExpiredObjectDeleteMarker"`
}

type xmlNoncurrentExpiration struct {
	NoncurrentDays          *int `xml:"NoncurrentDays"`
	NewerNoncurrentVersions *int `xml:"NewerNoncurrentVersions"`
}

type xmlNoncurrentTransition struct {
	NoncurrentDays *int   `xml:"NoncurrentDays"`
	StorageClass   string `xml:"StorageClass"`
}

type xmlAbortIncompleteMultipart struct {
	DaysAfterInitiation *int `xml:"DaysAfterInitiation"`
}

// ParseConfiguration parses a full S3 LifecycleConfiguration XML document with
// one or more rules, filters (prefix, tags, size, And), transitions, expiration,
// noncurrent version actions, and stale multipart abort rules.
func ParseConfiguration(body []byte) (Configuration, error) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	var raw xmlLifecycleConfiguration
	if err := decoder.Decode(&raw); err != nil {
		return Configuration{}, err
	}
	// Reject trailing tokens / second root element.
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Configuration{}, err
		}
		if cd, ok := tok.(xml.CharData); ok && len(bytes.TrimSpace(cd)) == 0 {
			continue
		}
		return Configuration{}, ErrUnsupported
	}
	if raw.XMLName.Local != "LifecycleConfiguration" || len(raw.Rules) == 0 || len(raw.Rules) > 1000 {
		return Configuration{}, ErrUnsupported
	}

	seenIDs := make(map[string]bool, len(raw.Rules))
	rules := make([]Rule, 0, len(raw.Rules))
	for i, xr := range raw.Rules {
		if xr.Prefix != nil && xr.Filter != nil {
			return Configuration{}, fmt.Errorf("%w: rule cannot specify both Prefix and Filter", ErrUnsupported)
		}
		if len(xr.ID) > 255 {
			return Configuration{}, fmt.Errorf("%w: rule ID too long", ErrUnsupported)
		}
		if xr.ID != "" {
			if seenIDs[xr.ID] {
				return Configuration{}, fmt.Errorf("%w: duplicate rule ID %q", ErrUnsupported, xr.ID)
			}
			seenIDs[xr.ID] = true
		}
		if xr.Status != "Enabled" && xr.Status != "Disabled" {
			return Configuration{}, fmt.Errorf("%w: invalid rule status %q", ErrUnsupported, xr.Status)
		}

		rule := Rule{
			ID:     xr.ID,
			Status: xr.Status,
		}
		if rule.ID == "" {
			rule.ID = "rule-" + strconv.Itoa(i+1)
		}

		if xr.Prefix != nil {
			if len(*xr.Prefix) > 1024 {
				return Configuration{}, fmt.Errorf("%w: prefix too long", ErrUnsupported)
			}
			rule.Prefix = *xr.Prefix
			rule.Filter.Prefix = *xr.Prefix
		} else if xr.Filter != nil {
			f, err := parseFilter(xr.Filter)
			if err != nil {
				return Configuration{}, err
			}
			rule.Filter = f
			rule.Prefix = f.Prefix
		}

		hasAction := false
		for _, tr := range xr.Transitions {
			if tr.StorageClass != OnlineClass && tr.StorageClass != ArchiveClass {
				return Configuration{}, fmt.Errorf("%w: unsupported storage class %q", ErrUnsupported, tr.StorageClass)
			}
			if (tr.Days != nil) == (strings.TrimSpace(tr.Date) != "") {
				return Configuration{}, fmt.Errorf("%w: transition requires exactly one of Days or Date", ErrUnsupported)
			}
			t := Transition{StorageClass: tr.StorageClass}
			if tr.Days != nil {
				if *tr.Days < 0 || *tr.Days > 36500 || (tr.StorageClass == OnlineClass && *tr.Days < 30) {
					return Configuration{}, fmt.Errorf("%w: unsupported Days for transition class", ErrUnsupported)
				}
				t.Days = *tr.Days
			} else {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(tr.Date))
				if err != nil {
					return Configuration{}, err
				}
				t.Date = &parsed
			}
			rule.Transitions = append(rule.Transitions, t)
			hasAction = true
		}
		if len(rule.Transitions) > 0 {
			rule.Class = rule.Transitions[0].StorageClass
			rule.Days = rule.Transitions[0].Days
		}

		if xr.Expiration != nil {
			exp := &Expiration{}
			setCount := 0
			if xr.Expiration.Days != nil {
				if *xr.Expiration.Days < 1 || *xr.Expiration.Days > 36500 {
					return Configuration{}, fmt.Errorf("%w: invalid Expiration Days", ErrUnsupported)
				}
				exp.Days = *xr.Expiration.Days
				setCount++
			}
			if strings.TrimSpace(xr.Expiration.Date) != "" {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(xr.Expiration.Date))
				if err != nil {
					return Configuration{}, err
				}
				exp.Date = &parsed
				setCount++
			}
			if xr.Expiration.ExpiredObjectDeleteMarker != nil {
				exp.ExpiredObjectDeleteMarker = *xr.Expiration.ExpiredObjectDeleteMarker
				setCount++
			}
			if setCount != 1 {
				return Configuration{}, fmt.Errorf("%w: invalid Expiration specification", ErrUnsupported)
			}
			rule.Expiration = exp
			hasAction = true
		}

		if xr.NoncurrentVersionExpiration != nil {
			if xr.NoncurrentVersionExpiration.NoncurrentDays == nil || *xr.NoncurrentVersionExpiration.NoncurrentDays < 1 {
				return Configuration{}, fmt.Errorf("%w: invalid NoncurrentDays", ErrUnsupported)
			}
			newer := 0
			if xr.NoncurrentVersionExpiration.NewerNoncurrentVersions != nil {
				if *xr.NoncurrentVersionExpiration.NewerNoncurrentVersions < 1 {
					return Configuration{}, fmt.Errorf("%w: invalid NewerNoncurrentVersions", ErrUnsupported)
				}
				newer = *xr.NoncurrentVersionExpiration.NewerNoncurrentVersions
			}
			rule.NoncurrentVersionExpiration = &NoncurrentVersionExpiration{
				NoncurrentDays:          *xr.NoncurrentVersionExpiration.NoncurrentDays,
				NewerNoncurrentVersions: newer,
			}
			hasAction = true
		}

		for _, ntr := range xr.NoncurrentVersionTransitions {
			if ntr.StorageClass != OnlineClass && ntr.StorageClass != ArchiveClass {
				return Configuration{}, fmt.Errorf("%w: unsupported noncurrent storage class %q", ErrUnsupported, ntr.StorageClass)
			}
			if ntr.NoncurrentDays == nil || *ntr.NoncurrentDays < 0 {
				return Configuration{}, fmt.Errorf("%w: invalid noncurrent transition days", ErrUnsupported)
			}
			rule.NoncurrentVersionTransitions = append(rule.NoncurrentVersionTransitions, NoncurrentVersionTransition{
				NoncurrentDays: *ntr.NoncurrentDays,
				StorageClass:   ntr.StorageClass,
			})
			hasAction = true
		}

		if xr.AbortIncompleteMultipartUpload != nil {
			if xr.AbortIncompleteMultipartUpload.DaysAfterInitiation == nil || *xr.AbortIncompleteMultipartUpload.DaysAfterInitiation < 1 {
				return Configuration{}, fmt.Errorf("%w: invalid DaysAfterInitiation", ErrUnsupported)
			}
			rule.AbortIncompleteMultipartDays = *xr.AbortIncompleteMultipartUpload.DaysAfterInitiation
			hasAction = true
		}

		if !hasAction {
			return Configuration{}, fmt.Errorf("%w: rule has no action", ErrUnsupported)
		}
		rules = append(rules, rule)
	}
	return Configuration{Rules: rules}, nil
}

func parseFilter(xf *xmlFilter) (Filter, error) {
	f := Filter{}
	if xf.And != nil {
		if len(xf.And.Prefix) > 1024 {
			return Filter{}, fmt.Errorf("%w: prefix too long", ErrUnsupported)
		}
		f.Prefix = xf.And.Prefix
		f.ObjectSizeGreaterThan = xf.And.ObjectSizeGreaterThan
		f.ObjectSizeLessThan = xf.And.ObjectSizeLessThan
		if len(xf.And.Tags) > 0 {
			f.Tags = make(map[string]string, len(xf.And.Tags))
			for _, t := range xf.And.Tags {
				if t.Key == "" || t.Value == nil {
					return Filter{}, fmt.Errorf("%w: tag filter requires Key and Value", ErrUnsupported)
				}
				f.Tags[t.Key] = *t.Value
			}
		}
		return f, nil
	}
	if len(xf.Prefix) > 1024 {
		return Filter{}, fmt.Errorf("%w: prefix too long", ErrUnsupported)
	}
	f.Prefix = xf.Prefix
	f.ObjectSizeGreaterThan = xf.ObjectSizeGreaterThan
	f.ObjectSizeLessThan = xf.ObjectSizeLessThan
	if xf.Tag != nil {
		if xf.Tag.Key == "" || xf.Tag.Value == nil {
			return Filter{}, fmt.Errorf("%w: tag filter requires Key and Value", ErrUnsupported)
		}
		f.Tags = map[string]string{xf.Tag.Key: *xf.Tag.Value}
	}
	return f, nil
}
