package s3policy

import "testing"

func TestPolicyEvaluateAllowDenyAndConditions(t *testing.T) {
	raw := `{
		"Version": "2012-10-17",
		"Statement": [
			{
				"Sid": "PublicReadDocs",
				"Effect": "Allow",
				"Principal": "*",
				"Action": ["s3:GetObject"],
				"Resource": "arn:aws:s3:::photos/public/*"
			},
			{
				"Sid": "DenyNonTLS",
				"Effect": "Deny",
				"Principal": {"AWS": "*"},
				"Action": "s3:*",
				"Resource": "arn:aws:s3:::photos/public/secret/*",
				"Condition": {
					"Bool": {"aws:SecureTransport": "false"}
				}
			},
			{
				"Sid": "OfficeIPPut",
				"Effect": "Allow",
				"Principal": {"AWS": "user-42"},
				"Action": "s3:PutObject",
				"Resource": "arn:aws:s3:::photos/*",
				"Condition": {
					"IpAddress": {"aws:SourceIp": "10.20.0.0/16"}
				}
			}
		]
	}`

	doc, err := Parse([]byte(raw), "photos")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !IsPublic(doc) {
		t.Fatal("expected policy to be detected as public")
	}

	// Anonymous GET on public/* allowed.
	if got := Evaluate(doc, EvalRequest{Anonymous: true, Action: "s3:GetObject", Bucket: "photos", ObjectKey: "public/cat.jpg"}); got != DecisionAllow {
		t.Fatalf("anon public GET = %v, want Allow", got)
	}
	// Anonymous GET on private/* implicitly denied.
	if got := Evaluate(doc, EvalRequest{Anonymous: true, Action: "s3:GetObject", Bucket: "photos", ObjectKey: "private/cat.jpg"}); got != DecisionImplicitDeny {
		t.Fatalf("anon private GET = %v, want ImplicitDeny", got)
	}
	// Explicit Deny overrides Allow on HTTP for secret/*.
	if got := Evaluate(doc, EvalRequest{Anonymous: true, Action: "s3:GetObject", Bucket: "photos", ObjectKey: "public/secret/x.txt", SecureTransport: false}); got != DecisionDeny {
		t.Fatalf("insecure secret GET = %v, want Deny", got)
	}
	if got := Evaluate(doc, EvalRequest{Anonymous: true, Action: "s3:GetObject", Bucket: "photos", ObjectKey: "public/secret/x.txt", SecureTransport: true}); got != DecisionAllow {
		t.Fatalf("secure secret GET = %v, want Allow", got)
	}
	// IP CIDR condition.
	if got := Evaluate(doc, EvalRequest{PrincipalUserID: "user-42", Action: "s3:PutObject", Bucket: "photos", ObjectKey: "a.bin", SourceIP: "10.20.3.4"}); got != DecisionAllow {
		t.Fatalf("office IP PUT = %v, want Allow", got)
	}
	if got := Evaluate(doc, EvalRequest{PrincipalUserID: "user-42", Action: "s3:PutObject", Bucket: "photos", ObjectKey: "a.bin", SourceIP: "192.168.1.5"}); got != DecisionImplicitDeny {
		t.Fatalf("non-office IP PUT = %v, want ImplicitDeny", got)
	}

	// Wrong bucket ARN must fail validation.
	if _, err := Parse([]byte(`{"Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::other/*"}]}`), "photos"); err == nil {
		t.Fatal("expected wrong bucket resource to fail Parse")
	}
}
