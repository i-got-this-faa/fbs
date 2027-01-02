package s3

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
)

const (
	streamingUnsignedTrailer = "STREAMING-UNSIGNED-PAYLOAD-TRAILER"
	streamingSignedPayload   = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD"
	streamingSignedTrailer   = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER"
)

var (
	errInvalidChunkedStream = errors.New("invalid aws-chunked stream")
	errChunkSignatureFailed = errors.New("aws-chunked signature mismatch")
)

func isStreamingPayloadHash(value string) bool {
	switch strings.TrimSpace(value) {
	case streamingUnsignedTrailer, streamingSignedPayload, streamingSignedTrailer:
		return true
	default:
		return false
	}
}

func isAWSChunkedRequest(r *http.Request) bool {
	if isStreamingPayloadHash(r.Header.Get("X-Amz-Content-SHA256")) {
		return true
	}
	for token := range strings.SplitSeq(r.Header.Get("Content-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(token), "aws-chunked") {
			return true
		}
	}
	return false
}

// stripAWSChunkedEncoding removes the transport-only "aws-chunked" token from
// Content-Encoding while preserving real content encodings such as "gzip".
func stripAWSChunkedEncoding(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var kept []string
	for token := range strings.SplitSeq(raw, ",") {
		trimmed := strings.TrimSpace(token)
		if trimmed == "" || strings.EqualFold(trimmed, "aws-chunked") {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, ", ")
}

type awsChunkedReader struct {
	br               *bufio.Reader
	signed           bool
	signedTrailer    bool
	signing          *auth.StreamSigningInfo
	prevSig          string
	expectedDecoded  int64 // -1 when x-amz-decoded-content-length is absent
	totalDecoded     int64
	remainingInChunk int64
	chunkBuf         []byte
	chunkOffset      int
	eof              bool
	trailers         http.Header
	allowedTrailers  map[string]bool
}

func newAWSChunkedReader(r *http.Request) (*awsChunkedReader, error) {
	payloadHash := strings.TrimSpace(r.Header.Get("X-Amz-Content-SHA256"))
	signed := payloadHash == streamingSignedPayload || payloadHash == streamingSignedTrailer
	signedTrailer := payloadHash == streamingSignedTrailer

	var signing *auth.StreamSigningInfo
	var prevSig string
	if signed {
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || principal.StreamSigning == nil {
			return nil, errChunkSignatureFailed
		}
		signing = principal.StreamSigning
		prevSig = signing.SeedSignature
	}

	expectedDecoded := int64(-1)
	if rawLen := strings.TrimSpace(r.Header.Get("x-amz-decoded-content-length")); rawLen != "" {
		parsed, err := strconv.ParseInt(rawLen, 10, 64)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("%w: invalid x-amz-decoded-content-length", errInvalidChunkedStream)
		}
		expectedDecoded = parsed
	}

	allowed := make(map[string]bool)
	for _, h := range r.Header.Values("x-amz-trailer") {
		for token := range strings.SplitSeq(h, ",") {
			if name := strings.ToLower(strings.TrimSpace(token)); name != "" {
				allowed[name] = true
			}
		}
	}

	return &awsChunkedReader{
		br:              bufio.NewReaderSize(r.Body, 64*1024),
		signed:          signed,
		signedTrailer:   signedTrailer,
		signing:         signing,
		prevSig:         prevSig,
		expectedDecoded: expectedDecoded,
		trailers:        make(http.Header),
		allowedTrailers: allowed,
	}, nil
}

func (c *awsChunkedReader) Trailers() http.Header {
	return c.trailers
}

func (c *awsChunkedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if c.chunkOffset < len(c.chunkBuf) {
			n := copy(p, c.chunkBuf[c.chunkOffset:])
			c.chunkOffset += n
			if c.chunkOffset == len(c.chunkBuf) {
				c.chunkBuf = nil
				c.chunkOffset = 0
			}
			return n, nil
		}
		if c.remainingInChunk > 0 {
			toRead := int64(len(p))
			if toRead > c.remainingInChunk {
				toRead = c.remainingInChunk
			}
			n, err := c.br.Read(p[:toRead])
			c.remainingInChunk -= int64(n)
			c.totalDecoded += int64(n)
			if c.remainingInChunk == 0 {
				if crlfErr := c.consumeCRLF(); crlfErr != nil {
					return n, crlfErr
				}
			}
			if err != nil && !(err == io.EOF && c.remainingInChunk == 0) {
				return n, fmt.Errorf("%w: %v", errInvalidChunkedStream, err)
			}
			return n, nil
		}
		if c.eof {
			return 0, io.EOF
		}

		if err := c.nextChunk(); err != nil {
			return 0, err
		}
	}
}

func (c *awsChunkedReader) nextChunk() error {
	line, err := c.readLine()
	if err != nil {
		return fmt.Errorf("%w: read chunk header: %v", errInvalidChunkedStream, err)
	}
	sizeHex, ext, hasExt := strings.Cut(line, ";")
	size, err := strconv.ParseInt(strings.TrimSpace(sizeHex), 16, 64)
	if err != nil || size < 0 {
		return fmt.Errorf("%w: invalid chunk size %q", errInvalidChunkedStream, sizeHex)
	}

	var chunkSig string
	if c.signed {
		if !hasExt {
			return fmt.Errorf("%w: missing chunk-signature", errChunkSignatureFailed)
		}
		chunkSig, err = parseChunkSignature(ext)
		if err != nil {
			return err
		}
	}

	if size == 0 {
		if c.signed {
			if err := c.verifyChunkSignature(nil, chunkSig); err != nil {
				return err
			}
		}
		if err := c.readTrailers(); err != nil {
			return err
		}
		if c.expectedDecoded >= 0 && c.totalDecoded != c.expectedDecoded {
			return fmt.Errorf("%w: decoded length %d != expected %d", errInvalidChunkedStream, c.totalDecoded, c.expectedDecoded)
		}
		c.eof = true
		return nil
	}

	if c.signed {
		// Signed chunks are bounded (AWS SDKs use 64 KiB - 1 MiB); cap at 16 MiB.
		const maxSignedChunkBytes = 16 << 20
		if size > maxSignedChunkBytes {
			return fmt.Errorf("%w: signed chunk exceeds %d bytes", errInvalidChunkedStream, maxSignedChunkBytes)
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(c.br, data); err != nil {
			return fmt.Errorf("%w: read chunk payload: %v", errInvalidChunkedStream, err)
		}
		if err := c.consumeCRLF(); err != nil {
			return err
		}
		if err := c.verifyChunkSignature(data, chunkSig); err != nil {
			return err
		}
		c.totalDecoded += size
		c.chunkBuf = data
		c.chunkOffset = 0
		return nil
	}

	c.remainingInChunk = size
	return nil
}

func (c *awsChunkedReader) readTrailers() error {
	var trailerPairs [][2]string
	var trailerSig string
	for {
		line, err := c.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("%w: read trailer: %v", errInvalidChunkedStream, err)
		}
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return fmt.Errorf("%w: malformed trailer %q", errInvalidChunkedStream, line)
		}
		lowerName := strings.ToLower(strings.TrimSpace(name))
		trimmedVal := strings.TrimSpace(value)
		if lowerName == "x-amz-trailer-signature" {
			trailerSig = trimmedVal
			continue
		}
		c.trailers.Add(lowerName, trimmedVal)
		trailerPairs = append(trailerPairs, [2]string{lowerName, trimmedVal})
	}

	if c.signedTrailer {
		if trailerSig == "" {
			return fmt.Errorf("%w: missing x-amz-trailer-signature", errChunkSignatureFailed)
		}
		if err := c.verifyTrailerSignature(trailerPairs, trailerSig); err != nil {
			return err
		}
	}
	return nil
}

func (c *awsChunkedReader) verifyChunkSignature(data []byte, gotSig string) error {
	chunkHash := sha256.Sum256(data)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256-PAYLOAD",
		c.signing.AmzDate,
		c.signing.CredentialScope,
		c.prevSig,
		auth.EmptyStringHash,
		hex.EncodeToString(chunkHash[:]),
	}, "\n")
	expected := computeHMACSHA256Hex(c.signing.SigningKey, stringToSign)
	if !hmac.Equal([]byte(gotSig), []byte(expected)) {
		return errChunkSignatureFailed
	}
	c.prevSig = gotSig
	return nil
}

func (c *awsChunkedReader) verifyTrailerSignature(pairs [][2]string, gotSig string) error {
	slices.SortFunc(pairs, func(a, b [2]string) int {
		return strings.Compare(a[0], b[0])
	})
	var canonical strings.Builder
	for _, pair := range pairs {
		canonical.WriteString(pair[0])
		canonical.WriteByte(':')
		canonical.WriteString(pair[1])
		canonical.WriteByte('\n')
	}
	trailerHash := sha256.Sum256([]byte(canonical.String()))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256-TRAILER",
		c.signing.AmzDate,
		c.signing.CredentialScope,
		c.prevSig,
		hex.EncodeToString(trailerHash[:]),
	}, "\n")
	expected := computeHMACSHA256Hex(c.signing.SigningKey, stringToSign)
	if !hmac.Equal([]byte(gotSig), []byte(expected)) {
		return errChunkSignatureFailed
	}
	return nil
}

func computeHMACSHA256Hex(key []byte, data string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

func parseChunkSignature(ext string) (string, error) {
	for param := range strings.SplitSeq(ext, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "chunk-signature") {
			sig := strings.TrimSpace(v)
			if len(sig) == 64 {
				return sig, nil
			}
		}
	}
	return "", fmt.Errorf("%w: invalid chunk-signature extension", errChunkSignatureFailed)
}

func (c *awsChunkedReader) readLine() (string, error) {
	line, err := c.br.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && line == "" {
			return "", io.EOF
		}
		if !errors.Is(err, io.EOF) {
			return "", err
		}
	}
	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")
	return line, nil
}

func (c *awsChunkedReader) consumeCRLF() error {
	b1, err := c.br.ReadByte()
	if err != nil {
		return fmt.Errorf("%w: expected CR after chunk: %v", errInvalidChunkedStream, err)
	}
	if b1 == '\n' {
		return nil
	}
	if b1 != '\r' {
		return fmt.Errorf("%w: unexpected byte after chunk: %q", errInvalidChunkedStream, b1)
	}
	b2, err := c.br.ReadByte()
	if err != nil || b2 != '\n' {
		return fmt.Errorf("%w: expected LF after CR", errInvalidChunkedStream)
	}
	return nil
}
