package s3

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
	"net/http"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
)

type checksumPipeline struct {
	md5Hash  hash.Hash
	checks   []checksumCheck
	computed map[string]checksumComputer
	writer   io.Writer
}

type checksumCheck struct {
	name     string
	expected []byte
	sum      func() []byte
}

type checksumComputer struct {
	size int
	sum  func() []byte
}

func newChecksumPipeline(r *http.Request) (*checksumPipeline, error) {
	header := r.Header
	md5Hash := md5.New()
	writers := []io.Writer{md5Hash}

	checks := []checksumCheck{}
	computed := make(map[string]checksumComputer)

	if value := header.Get("Content-MD5"); value != "" {
		expected, err := decodeChecksum(value)
		if err != nil || len(expected) != md5.Size {
			return nil, fmt.Errorf("%s: %w", "Content-MD5", errInvalidDigest)
		}
		checks = append(checks, checksumCheck{
			name:     "Content-MD5",
			expected: expected,
			sum: func() []byte {
				return md5Hash.Sum(nil)
			},
		})
	}

	principal, _ := auth.PrincipalFromContext(r.Context())
	var payloadHash hash.Hash
	for _, value := range []string{strings.TrimSpace(header.Get("X-Amz-Content-SHA256")), principal.SignedPayloadHash} {
		if value == "" || value == unsignedPayloadHash || isStreamingPayloadHash(value) {
			continue
		}
		expected, err := hex.DecodeString(value)
		if err != nil || len(expected) != sha256.Size {
			return nil, fmt.Errorf("%s: %w", "X-Amz-Content-SHA256", errInvalidDigest)
		}
		if payloadHash == nil {
			payloadHash = sha256.New()
			writers = append(writers, payloadHash)
		}
		checks = append(checks, checksumCheck{
			name:     "X-Amz-Content-SHA256",
			expected: expected,
			sum: func() []byte {
				return payloadHash.Sum(nil)
			},
		})
	}

	requested := requestedChecksums(header)

	ensureAlgorithm := func(headerName string) error {
		if _, ok := computed[headerName]; ok {
			return nil
		}
		switch headerName {
		case "x-amz-checksum-sha1":
			h := sha1.New()
			writers = append(writers, h)
			computed[headerName] = checksumComputer{size: sha1.Size, sum: func() []byte { return h.Sum(nil) }}
		case "x-amz-checksum-sha256":
			h := sha256.New()
			writers = append(writers, h)
			computed[headerName] = checksumComputer{size: sha256.Size, sum: func() []byte { return h.Sum(nil) }}
		case "x-amz-checksum-crc32":
			h := crc32.New(crc32.IEEETable)
			writers = append(writers, h)
			computed[headerName] = checksumComputer{size: crc32.Size, sum: func() []byte {
				sum := make([]byte, crc32.Size)
				binary.BigEndian.PutUint32(sum, h.Sum32())
				return sum
			}}
		case "x-amz-checksum-crc32c":
			h := crc32.New(crc32.MakeTable(crc32.Castagnoli))
			writers = append(writers, h)
			computed[headerName] = checksumComputer{size: crc32.Size, sum: func() []byte {
				sum := make([]byte, crc32.Size)
				binary.BigEndian.PutUint32(sum, h.Sum32())
				return sum
			}}
		case "x-amz-checksum-crc64nvme":
			h := crc64.New(crc64NVMeTable)
			writers = append(writers, h)
			computed[headerName] = checksumComputer{size: crc64.Size, sum: func() []byte { return h.Sum(nil) }}
		}
		return nil
	}

	for _, headerName := range partChecksumHeaders {
		value := strings.TrimSpace(header.Get(headerName))
		if value == "" && !requested[headerName] {
			continue
		}
		_ = ensureAlgorithm(headerName)
		if value != "" {
			comp := computed[headerName]
			expected, err := decodeChecksum(value)
			if err != nil || len(expected) != comp.size {
				return nil, fmt.Errorf("%s: %w", headerName, errInvalidChecksum)
			}
			checks = append(checks, checksumCheck{
				name:     headerName,
				expected: expected,
				sum:      comp.sum,
			})
		}
	}

	return &checksumPipeline{
		md5Hash:  md5Hash,
		checks:   checks,
		computed: computed,
		writer:   io.MultiWriter(writers...),
	}, nil
}

func requestedChecksums(header http.Header) map[string]bool {
	out := make(map[string]bool)
	for _, raw := range header.Values("x-amz-trailer") {
		for token := range strings.SplitSeq(raw, ",") {
			if name := strings.ToLower(strings.TrimSpace(token)); name != "" {
				out[name] = true
			}
		}
	}
	for _, algoHeader := range []string{"x-amz-sdk-checksum-algorithm", "x-amz-checksum-algorithm"} {
		if algo := strings.ToLower(strings.TrimSpace(header.Get(algoHeader))); algo != "" {
			out["x-amz-checksum-"+algo] = true
		}
	}
	return out
}

// Go's CRC64 implementation expects the reflected CRC64-NVME polynomial.
// Reference: https://github.com/awslabs/aws-checksums/blob/main/tests/crc64_test.c
var crc64NVMeTable = crc64.MakeTable(0x9a6c9329ac4bc9b5)

func (p *checksumPipeline) Reader(r io.Reader) io.Reader {
	return io.TeeReader(r, p.writer)
}

func (p *checksumPipeline) ETag() string {
	return hex.EncodeToString(p.md5Hash.Sum(nil))
}

// Checksums returns a map of all computed checksums keyed by header name.
// Includes checksums provided in request headers, trailers, or requested via algorithm headers.
func (p *checksumPipeline) Checksums() map[string]string {
	cksum := make(map[string]string, len(p.computed))
	for name, comp := range p.computed {
		cksum[name] = base64.StdEncoding.EncodeToString(comp.sum())
	}
	return cksum
}

func (p *checksumPipeline) Validate() error {
	return p.ValidateWithTrailers(nil)
}

func (p *checksumPipeline) ValidateWithTrailers(trailers http.Header) error {
	for _, check := range p.checks {
		if !bytes.Equal(check.expected, check.sum()) {
			return fmt.Errorf("%s: %w", check.name, errChecksumMismatch)
		}
	}
	if trailers == nil {
		return nil
	}
	for _, headerName := range partChecksumHeaders {
		raw := strings.TrimSpace(trailers.Get(headerName))
		if raw == "" {
			continue
		}
		comp, ok := p.computed[headerName]
		if !ok {
			return fmt.Errorf("%s: %w", headerName, errInvalidChecksum)
		}
		expected, err := decodeChecksum(raw)
		if err != nil || len(expected) != comp.size {
			return fmt.Errorf("%s: %w", headerName, errInvalidDigest)
		}
		if !bytes.Equal(expected, comp.sum()) {
			return fmt.Errorf("%s: %w", headerName, errChecksumMismatch)
		}
	}
	return nil
}

func decodeChecksum(value string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(value)
}

type checksumError string

func (e checksumError) Error() string {
	return string(e)
}

const (
	errInvalidDigest    checksumError = "invalid digest"
	errInvalidChecksum  checksumError = "invalid checksum"
	errChecksumMismatch checksumError = "checksum mismatch"
)
