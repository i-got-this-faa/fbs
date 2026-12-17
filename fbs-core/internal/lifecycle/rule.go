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

type Rule struct {
	ID, Prefix, Status, Class string
	Days                      int
}

func (r Rule) Eligible(key string, size int64, modified, now time.Time) bool {
	// S3 lifecycle counts whole days from midnight following creation. STANDARD_IA
	// does not transition objects smaller than 128 KiB under the default size policy.
	next := modified.UTC().AddDate(0, 0, r.Days)
	y, m, d := next.Date()
	due := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if !next.Equal(due) {
		due = due.AddDate(0, 0, 1)
	}
	return r.Status == "Enabled" && size >= 128*1024 && strings.HasPrefix(key, r.Prefix) && !now.Before(due)
}

// Parse accepts exactly one transition. Never silently drop an unsupported
// filter or expiry action: doing so could broaden the set of affected keys.
func Parse(body []byte) (Rule, error) {
	allowed := map[string]bool{"LifecycleConfiguration": true, "LifecycleConfiguration/Rule": true, "Rule/ID": true, "Rule/Filter": true, "Rule/Prefix": true, "Filter/Prefix": true, "Rule/Status": true, "Rule/Transition": true, "Transition/Days": true, "Transition/StorageClass": true}
	leaves := map[string]bool{"ID": true, "Prefix": true, "Status": true, "Days": true, "StorageClass": true}
	seen := map[string]bool{}
	values := map[string]string{}
	var path []string
	var value strings.Builder
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Rule{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if t.Name.Space != "" && t.Name.Space != Namespace {
				return Rule{}, ErrUnsupported
			}
			for _, a := range t.Attr {
				if a.Name.Local != "xmlns" && a.Name.Space != "xmlns" {
					return Rule{}, ErrUnsupported
				}
			}
			edge := name
			if len(path) > 0 {
				edge = path[len(path)-1] + "/" + name
			}
			if !allowed[edge] || seen[edge] {
				return Rule{}, ErrUnsupported
			}
			seen[edge] = true
			path = append(path, name)
			value.Reset()
		case xml.CharData:
			if len(path) > 0 && leaves[path[len(path)-1]] {
				value.Write(t)
			} else if strings.TrimSpace(string(t)) != "" {
				return Rule{}, ErrUnsupported
			}
		case xml.EndElement:
			if len(path) == 0 {
				return Rule{}, ErrUnsupported
			}
			name := t.Name.Local
			if leaves[name] {
				values[name] = value.String()
			}
			path = path[:len(path)-1]
			value.Reset()
		case xml.ProcInst:
			if t.Target != "xml" || len(seen) != 0 {
				return Rule{}, ErrUnsupported
			}
		case xml.Directive:
			return Rule{}, ErrUnsupported
		}
	}
	if len(path) != 0 || !seen["LifecycleConfiguration/Rule"] || seen["Rule/Filter"] && seen["Rule/Prefix"] || !seen["Transition/Days"] || (values["StorageClass"] != OnlineClass && values["StorageClass"] != ArchiveClass) || len(values["ID"]) > 255 || len(values["Prefix"]) > 1024 {
		return Rule{}, ErrUnsupported
	}
	if values["Status"] != "Enabled" && values["Status"] != "Disabled" {
		return Rule{}, ErrUnsupported
	}
	days, err := strconv.Atoi(values["Days"])
	if err != nil || days < 0 || (values["StorageClass"] == OnlineClass && days < 30) || days > 36500 {
		return Rule{}, fmt.Errorf("%w: unsupported Days for requested transition class", ErrUnsupported)
	}
	return Rule{values["ID"], values["Prefix"], values["Status"], values["StorageClass"], days}, nil
}
