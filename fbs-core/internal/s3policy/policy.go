package s3policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

type Decision int

const (
	DecisionImplicitDeny Decision = iota
	DecisionAllow
	DecisionDeny
)

var ErrMalformedPolicy = errors.New("malformed bucket policy")

type Document struct {
	Version   string        `json:"Version,omitempty"`
	ID        string        `json:"Id,omitempty"`
	Statement StatementList `json:"Statement"`
}

type StatementList []Statement

func (s *StatementList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return ErrMalformedPolicy
	}
	if trimmed[0] == '[' {
		var list []Statement
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*s = list
		return nil
	}
	var single Statement
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return err
	}
	*s = []Statement{single}
	return nil
}

type StringOrSlice []string

func (s *StringOrSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*s = list
		return nil
	}
	var single string
	if err := json.Unmarshal(trimmed, &single); err == nil {
		*s = []string{single}
		return nil
	}
	// Accept JSON bools/numbers coerced to strings inside Condition blocks.
	var anyVal any
	if err := json.Unmarshal(trimmed, &anyVal); err != nil {
		return err
	}
	switch v := anyVal.(type) {
	case bool:
		*s = []string{strconv.FormatBool(v)}
	case float64:
		*s = []string{strconv.FormatFloat(v, 'f', -1, 64)}
	default:
		return ErrMalformedPolicy
	}
	return nil
}

type PrincipalSpec struct {
	Wildcard bool
	Values   []string
}

func (p *PrincipalSpec) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return ErrMalformedPolicy
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		if s == "*" {
			p.Wildcard = true
			return nil
		}
		p.Values = []string{s}
		return nil
	}
	var obj map[string]StringOrSlice
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	if len(obj) == 0 {
		return ErrMalformedPolicy
	}
	for k, vals := range obj {
		if k != "AWS" && k != "CanonicalUser" && k != "Service" && k != "Federated" {
			return fmt.Errorf("%w: unsupported principal key %q", ErrMalformedPolicy, k)
		}
		for _, v := range vals {
			if v == "*" {
				p.Wildcard = true
			} else {
				p.Values = append(p.Values, v)
			}
		}
	}
	return nil
}

type Statement struct {
	Sid          string                              `json:"Sid,omitempty"`
	Effect       string                              `json:"Effect"`
	Principal    *PrincipalSpec                      `json:"Principal,omitempty"`
	NotPrincipal *PrincipalSpec                      `json:"NotPrincipal,omitempty"`
	Action       StringOrSlice                       `json:"Action,omitempty"`
	NotAction    StringOrSlice                       `json:"NotAction,omitempty"`
	Resource     StringOrSlice                       `json:"Resource,omitempty"`
	NotResource  StringOrSlice                       `json:"NotResource,omitempty"`
	Condition    map[string]map[string]StringOrSlice `json:"Condition,omitempty"`
}

// Parse validates raw JSON as an S3 bucket policy targeting bucketName.
func Parse(raw []byte, bucketName string) (*Document, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrMalformedPolicy
	}
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedPolicy, err)
	}
	if len(doc.Statement) == 0 {
		return nil, fmt.Errorf("%w: policy must contain at least one statement", ErrMalformedPolicy)
	}
	bucketARN := "arn:aws:s3:::" + bucketName
	for _, st := range doc.Statement {
		if st.Effect != "Allow" && st.Effect != "Deny" {
			return nil, fmt.Errorf("%w: invalid Effect %q", ErrMalformedPolicy, st.Effect)
		}
		if (st.Principal == nil) == (st.NotPrincipal == nil) {
			return nil, fmt.Errorf("%w: statement must specify Principal or NotPrincipal", ErrMalformedPolicy)
		}
		if len(st.Action) == 0 && len(st.NotAction) == 0 {
			return nil, fmt.Errorf("%w: statement must specify Action or NotAction", ErrMalformedPolicy)
		}
		if len(st.Resource) == 0 && len(st.NotResource) == 0 {
			return nil, fmt.Errorf("%w: statement must specify Resource or NotResource", ErrMalformedPolicy)
		}
		for _, res := range st.Resource {
			if !resourceTargetsBucket(res, bucketARN) {
				return nil, fmt.Errorf("%w: resource %q does not match bucket %q", ErrMalformedPolicy, res, bucketName)
			}
		}
		for _, res := range st.NotResource {
			if !resourceTargetsBucket(res, bucketARN) {
				return nil, fmt.Errorf("%w: resource %q does not match bucket %q", ErrMalformedPolicy, res, bucketName)
			}
		}
	}
	return &doc, nil
}

func resourceTargetsBucket(res, bucketARN string) bool {
	if res == bucketARN || strings.HasPrefix(res, bucketARN+"/") {
		return true
	}
	// Accept partition wildcards such as arn:*:s3:::bucket or arn:aws-cn:s3:::bucket/*.
	if idx := strings.Index(res, ":s3:::"); idx >= 0 {
		tail := res[idx+len(":s3:::"):]
		bucketName := strings.TrimPrefix(bucketARN, "arn:aws:s3:::")
		return tail == bucketName || strings.HasPrefix(tail, bucketName+"/")
	}
	return false
}

type EvalRequest struct {
	PrincipalUserID      string
	PrincipalAccessKeyID string
	Anonymous            bool
	Action               string
	Bucket               string
	ObjectKey            string
	SourceIP             string
	SecureTransport      bool
	Referer              string
	UserAgent            string
	Prefix               string
	Delimiter            string
	MaxKeys              string
	ACLHeader            string
	CopySource           string
	StorageClass         string
	ExistingObjectTags   map[string]string
	RequestObjectTags    map[string]string
}

func Evaluate(doc *Document, req EvalRequest) Decision {
	if doc == nil {
		return DecisionImplicitDeny
	}
	decision := DecisionImplicitDeny
	for _, st := range doc.Statement {
		if !statementMatches(st, req) {
			continue
		}
		if st.Effect == "Deny" {
			return DecisionDeny
		}
		if st.Effect == "Allow" {
			decision = DecisionAllow
		}
	}
	return decision
}

// IsPublic returns true when any Allow statement grants wildcard principal access
// without restricting it to a specific non-public identity.
func IsPublic(doc *Document) bool {
	if doc == nil {
		return false
	}
	for _, st := range doc.Statement {
		if st.Effect != "Allow" {
			continue
		}
		if st.Principal != nil && st.Principal.Wildcard {
			return true
		}
		if st.NotPrincipal != nil {
			return true
		}
	}
	return false
}

// DeniesSelfPolicyPut reports whether doc explicitly denies caller from putting
// bucket policies (used to enforce x-amz-confirm-remove-self-bucket-access).
func DeniesSelfPolicyPut(doc *Document, userID, accessKeyID, bucketName string) bool {
	return Evaluate(doc, EvalRequest{
		PrincipalUserID:      userID,
		PrincipalAccessKeyID: accessKeyID,
		Action:               "s3:PutBucketPolicy",
		Bucket:               bucketName,
	}) == DecisionDeny
}

func statementMatches(st Statement, req EvalRequest) bool {
	if !principalMatches(st, req) {
		return false
	}
	if !actionMatches(st, req.Action) {
		return false
	}
	if !resourceMatches(st, req.Bucket, req.ObjectKey) {
		return false
	}
	if !conditionsMatch(st.Condition, req) {
		return false
	}
	return true
}

func principalMatches(st Statement, req EvalRequest) bool {
	matchesSpec := func(spec *PrincipalSpec) bool {
		if spec.Wildcard {
			return true
		}
		if req.Anonymous {
			return false
		}
		for _, v := range spec.Values {
			if principalValueMatches(v, req.PrincipalUserID, req.PrincipalAccessKeyID) {
				return true
			}
		}
		return false
	}
	if st.Principal != nil {
		return matchesSpec(st.Principal)
	}
	if st.NotPrincipal != nil {
		return !matchesSpec(st.NotPrincipal)
	}
	return false
}

func principalValueMatches(pattern, userID, accessKeyID string) bool {
	if pattern == "*" {
		return true
	}
	if userID != "" && (pattern == userID || strings.HasSuffix(pattern, ":user/"+userID) || strings.HasSuffix(pattern, ":"+userID+":root") || strings.HasSuffix(pattern, ":root") && strings.Contains(pattern, ":"+userID+":")) {
		return true
	}
	if accessKeyID != "" && (pattern == accessKeyID || strings.HasSuffix(pattern, ":user/"+accessKeyID)) {
		return true
	}
	return false
}

func actionMatches(st Statement, action string) bool {
	lowerAction := strings.ToLower(action)
	if len(st.Action) > 0 {
		for _, pat := range st.Action {
			if matchGlob(strings.ToLower(pat), lowerAction) {
				return true
			}
		}
		return false
	}
	if len(st.NotAction) > 0 {
		for _, pat := range st.NotAction {
			if matchGlob(strings.ToLower(pat), lowerAction) {
				return false
			}
		}
		return true
	}
	return false
}

func resourceMatches(st Statement, bucket, key string) bool {
	target := "arn:aws:s3:::" + bucket
	if key != "" {
		target += "/" + key
	}
	matchPattern := func(pat string) bool {
		if idx := strings.Index(pat, ":s3:::"); idx >= 0 {
			pat = "arn:aws:s3:::" + pat[idx+len(":s3:::"):]
		}
		return matchGlob(pat, target)
	}
	if len(st.Resource) > 0 {
		for _, pat := range st.Resource {
			if matchPattern(pat) {
				return true
			}
		}
		return false
	}
	if len(st.NotResource) > 0 {
		for _, pat := range st.NotResource {
			if matchPattern(pat) {
				return false
			}
		}
		return true
	}
	return false
}

func conditionsMatch(cond map[string]map[string]StringOrSlice, req EvalRequest) bool {
	for op, kv := range cond {
		if !conditionOperatorMatches(op, kv, req) {
			return false
		}
	}
	return true
}

func conditionOperatorMatches(op string, kv map[string]StringOrSlice, req EvalRequest) bool {
	ifExists := false
	if trimmed, ok := strings.CutSuffix(op, "IfExists"); ok {
		op = trimmed
		ifExists = true
	}
	for key, expected := range kv {
		actual, present := lookupConditionKey(key, req)
		if !present {
			if ifExists {
				continue
			}
			if op == "Null" {
				if !anyMatch(expected, func(v string) bool { return strings.EqualFold(v, "true") }) {
					return false
				}
				continue
			}
			if strings.HasPrefix(op, "StringNot") || op == "NotIpAddress" || op == "NumericNotEquals" {
				continue
			}
			return false
		}
		switch op {
		case "Null":
			if !anyMatch(expected, func(v string) bool { return strings.EqualFold(v, "false") }) {
				return false
			}
		case "StringEquals":
			if !anyMatch(expected, func(v string) bool { return actual == v }) {
				return false
			}
		case "StringNotEquals":
			if anyMatch(expected, func(v string) bool { return actual == v }) {
				return false
			}
		case "StringEqualsIgnoreCase":
			if !anyMatch(expected, func(v string) bool { return strings.EqualFold(actual, v) }) {
				return false
			}
		case "StringNotEqualsIgnoreCase":
			if anyMatch(expected, func(v string) bool { return strings.EqualFold(actual, v) }) {
				return false
			}
		case "StringLike":
			if !anyMatch(expected, func(v string) bool { return matchGlob(v, actual) }) {
				return false
			}
		case "StringNotLike":
			if anyMatch(expected, func(v string) bool { return matchGlob(v, actual) }) {
				return false
			}
		case "Bool":
			if !anyMatch(expected, func(v string) bool { return strings.EqualFold(actual, v) }) {
				return false
			}
		case "IpAddress":
			if !anyMatch(expected, func(v string) bool { return ipMatches(v, actual) }) {
				return false
			}
		case "NotIpAddress":
			if anyMatch(expected, func(v string) bool { return ipMatches(v, actual) }) {
				return false
			}
		case "NumericEquals", "NumericNotEquals", "NumericLessThan", "NumericLessThanEquals", "NumericGreaterThan", "NumericGreaterThanEquals":
			if !numericMatches(op, actual, expected) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func lookupConditionKey(key string, req EvalRequest) (string, bool) {
	lower := strings.ToLower(key)
	switch lower {
	case "aws:securetransport":
		return strconv.FormatBool(req.SecureTransport), true
	case "aws:sourceip":
		return req.SourceIP, req.SourceIP != ""
	case "aws:referer":
		return req.Referer, req.Referer != ""
	case "aws:useragent":
		return req.UserAgent, req.UserAgent != ""
	case "aws:userid":
		return req.PrincipalUserID, req.PrincipalUserID != ""
	case "aws:principaltype":
		if req.Anonymous {
			return "Anonymous", true
		}
		return "User", true
	case "s3:prefix":
		return req.Prefix, true
	case "s3:delimiter":
		return req.Delimiter, req.Delimiter != ""
	case "s3:max-keys":
		return req.MaxKeys, req.MaxKeys != ""
	case "s3:x-amz-acl":
		return req.ACLHeader, req.ACLHeader != ""
	case "s3:x-amz-copy-source":
		return req.CopySource, req.CopySource != ""
	case "s3:x-amz-storage-class":
		return req.StorageClass, req.StorageClass != ""
	}
	if tagKey, ok := strings.CutPrefix(key, "s3:ExistingObjectTag/"); ok {
		v, exists := req.ExistingObjectTags[tagKey]
		return v, exists
	}
	if tagKey, ok := strings.CutPrefix(key, "s3:RequestObjectTag/"); ok {
		v, exists := req.RequestObjectTags[tagKey]
		return v, exists
	}
	return "", false
}

func anyMatch(values []string, fn func(string) bool) bool {
	for _, v := range values {
		if fn(v) {
			return true
		}
	}
	return false
}

func ipMatches(cidrOrIP, rawActual string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawActual))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if strings.Contains(cidrOrIP, "/") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(cidrOrIP))
		if err != nil {
			return false
		}
		return prefix.Contains(addr)
	}
	target, err := netip.ParseAddr(strings.TrimSpace(cidrOrIP))
	if err != nil {
		return false
	}
	return addr == target.Unmap()
}

func numericMatches(op, rawActual string, expected []string) bool {
	actual, err := strconv.ParseFloat(rawActual, 64)
	if err != nil {
		return false
	}
	check := func(v string) bool {
		want, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return false
		}
		switch op {
		case "NumericEquals":
			return actual == want
		case "NumericNotEquals":
			return actual != want
		case "NumericLessThan":
			return actual < want
		case "NumericLessThanEquals":
			return actual <= want
		case "NumericGreaterThan":
			return actual > want
		case "NumericGreaterThanEquals":
			return actual >= want
		default:
			return false
		}
	}
	if op == "NumericNotEquals" {
		for _, v := range expected {
			if !check(v) {
				return false
			}
		}
		return true
	}
	return anyMatch(expected, check)
}

// matchGlob matches pattern (supporting '*' and '?') against s.
func matchGlob(pattern, s string) bool {
	pIdx, sIdx := 0, 0
	starIdx, matchIdx := -1, 0
	for sIdx < len(s) {
		if pIdx < len(pattern) && (pattern[pIdx] == '?' || pattern[pIdx] == s[sIdx]) {
			pIdx++
			sIdx++
		} else if pIdx < len(pattern) && pattern[pIdx] == '*' {
			starIdx = pIdx
			matchIdx = sIdx
			pIdx++
		} else if starIdx != -1 {
			pIdx = starIdx + 1
			matchIdx++
			sIdx = matchIdx
		} else {
			return false
		}
	}
	for pIdx < len(pattern) && pattern[pIdx] == '*' {
		pIdx++
	}
	return pIdx == len(pattern)
}
