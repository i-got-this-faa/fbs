package auth

import (
	"context"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
)

// StreamSigningInfo holds the derived SigV4 signing key and seed state needed
// to verify STREAMING-AWS4-HMAC-SHA256-PAYLOAD chunk and trailer signatures.
type StreamSigningInfo struct {
	SeedSignature   string
	SigningKey      []byte
	AmzDate         string
	CredentialScope string
}

type Principal struct {
	UserID      string
	DisplayName string
	AccessKeyID string
	Role        iam.Role
	DevMode     bool
	// Anonymous is true for unauthenticated S3 requests that are evaluated
	// against bucket policies and ACLs instead of user grants.
	Anonymous bool
	// SignedHeaders is populated for SigV4-authenticated requests.
	SignedHeaders string
	// SignedPayloadHash is the payload hash authenticated by SigV4, from the
	// canonical request's header or query. It may be UNSIGNED-PAYLOAD.
	SignedPayloadHash string
	// StreamSigning is populated for SigV4 aws-chunked streaming payloads.
	StreamSigning *StreamSigningInfo
}

type principalKey struct{}
type canonicalURIKey struct{}
type virtualBucketKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// WithCanonicalURI preserves the original escaped request URI before virtual-host
// path rewriting so SigV4 and SigV2 verifiers sign the exact client URI.
func WithCanonicalURI(ctx context.Context, uri string) context.Context {
	return context.WithValue(ctx, canonicalURIKey{}, uri)
}

func CanonicalURIFromContext(ctx context.Context) (string, bool) {
	uri, ok := ctx.Value(canonicalURIKey{}).(string)
	return uri, ok
}

// WithVirtualBucket records the bucket extracted from a virtual-hosted Host
// header so SigV2 canonical resource building includes the bucket prefix.
func WithVirtualBucket(ctx context.Context, bucket string) context.Context {
	return context.WithValue(ctx, virtualBucketKey{}, bucket)
}

func VirtualBucketFromContext(ctx context.Context) (string, bool) {
	b, ok := ctx.Value(virtualBucketKey{}).(string)
	return b, ok
}
