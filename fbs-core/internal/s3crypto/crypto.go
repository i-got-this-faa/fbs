package s3crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultChunkSize is 64 KiB of plaintext per AES-256-GCM frame so Range
	// reads seek in O(1) without decrypting the entire object.
	DefaultChunkSize = 64 * 1024
	headerSize       = 4 + 1 + 4 + 12 // magic(4) + version(1) + chunkSize(4) + baseNonce(12)
	gcmTagSize       = 16
	formatVersion    = 1
)

var (
	magicBytes = [4]byte{'F', 'B', 'S', 'E'}

	ErrInvalidKey     = errors.New("invalid encryption key")
	ErrCorruptStream  = errors.New("corrupt encrypted stream")
	ErrDecryptFailed  = errors.New("decryption authentication failed")
)

// EncryptedSize returns the exact byte length of an FBSE stream produced by
// NewEncryptReader for a plaintext payload of plainSize bytes.
func EncryptedSize(plainSize int64) int64 {
	if plainSize <= 0 {
		return headerSize + gcmTagSize
	}
	chunks := (plainSize + DefaultChunkSize - 1) / DefaultChunkSize
	return headerSize + plainSize + chunks*gcmTagSize
}

// ParseMasterKey parses a 32-byte AES-256 key from hex (64 chars) or base64.
func ParseMasterKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrInvalidKey
	}
	if len(raw) == 64 {
		if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, fmt.Errorf("%w: must be 32 bytes encoded as hex or base64", ErrInvalidKey)
}

// LoadOrCreateMasterKey parses configuredKey when set, or loads/persists a
// local 32-byte key under dataDir so SSE-S3 works across restarts out of the box.
func LoadOrCreateMasterKey(configuredKey, dataDir string) ([]byte, error) {
	if strings.TrimSpace(configuredKey) != "" {
		return ParseMasterKey(configuredKey)
	}
	if strings.TrimSpace(dataDir) == "" {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		return key, nil
	}
	keyPath := filepath.Join(dataDir, ".fbs-sse-master.key")
	if data, err := os.ReadFile(keyPath); err == nil {
		return ParseMasterKey(string(data))
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	encoded := hex.EncodeToString(key)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, []byte(encoded+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// GenerateDEK creates a fresh 32-byte data encryption key.
func GenerateDEK() ([]byte, error) {
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	return dek, nil
}

// WrapKey encrypts dek under kek using AES-256-GCM and returns base64(nonce||ciphertext).
func WrapKey(kek, dek []byte) (string, error) {
	if len(kek) != 32 || len(dek) != 32 {
		return "", ErrInvalidKey
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, dek, []byte("fbs-dek-v1"))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// UnwrapKey decrypts a wrapped DEK created by WrapKey.
func UnwrapKey(kek []byte, wrapped string) ([]byte, error) {
	if len(kek) != 32 {
		return nil, ErrInvalidKey
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(wrapped))
	if err != nil {
		return nil, ErrCorruptStream
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize()+gcmTagSize {
		return nil, ErrCorruptStream
	}
	nonce := raw[:gcm.NonceSize()]
	plain, err := gcm.Open(nil, nonce, raw[gcm.NonceSize():], []byte("fbs-dek-v1"))
	if err != nil {
		return nil, ErrDecryptFailed
	}
	if len(plain) != 32 {
		return nil, ErrCorruptStream
	}
	return plain, nil
}

func chunkNonce(base [12]byte, chunkIdx uint64) [12]byte {
	var out [12]byte
	copy(out[:], base[:])
	var idxBytes [8]byte
	binary.BigEndian.PutUint64(idxBytes[:], chunkIdx)
	for i := range 8 {
		out[4+i] ^= idxBytes[i]
	}
	return out
}

func chunkAAD(chunkIdx uint64) [8]byte {
	var aad [8]byte
	binary.BigEndian.PutUint64(aad[:], chunkIdx)
	return aad
}

type encryptReader struct {
	src       io.Reader
	gcm       cipher.AEAD
	chunkSize int
	baseNonce [12]byte
	chunkIdx  uint64
	plainBuf  []byte
	out       []byte
	outOff    int
	wroteHdr  bool
	wroteAny  bool
	eof       bool
}

// NewEncryptReader wraps src so reads yield an authenticated chunked AES-256-GCM stream.
func NewEncryptReader(src io.Reader, key []byte) (io.Reader, error) {
	if len(key) != 32 {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var baseNonce [12]byte
	if _, err := rand.Read(baseNonce[:]); err != nil {
		return nil, err
	}
	return &encryptReader{
		src:       src,
		gcm:       gcm,
		chunkSize: DefaultChunkSize,
		baseNonce: baseNonce,
		plainBuf:  make([]byte, DefaultChunkSize),
	}, nil
}

func (e *encryptReader) Read(p []byte) (int, error) {
	for e.outOff >= len(e.out) {
		if e.eof {
			return 0, io.EOF
		}
		if !e.wroteHdr {
			hdr := make([]byte, headerSize)
			copy(hdr[0:4], magicBytes[:])
			hdr[4] = formatVersion
			binary.BigEndian.PutUint32(hdr[5:9], uint32(e.chunkSize))
			copy(hdr[9:21], e.baseNonce[:])
			e.out = hdr
			e.outOff = 0
			e.wroteHdr = true
			continue
		}
		n, err := io.ReadFull(e.src, e.plainBuf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, err
		}
		if n == 0 {
			e.eof = true
			if !e.wroteAny {
				// Authenticate empty payload with one empty chunk so wrong keys fail on open.
				nonce := chunkNonce(e.baseNonce, 0)
				aad := chunkAAD(0)
				e.out = e.gcm.Seal(nil, nonce[:], nil, aad[:])
				e.outOff = 0
				e.wroteAny = true
				continue
			}
			return 0, io.EOF
		}
		nonce := chunkNonce(e.baseNonce, e.chunkIdx)
		aad := chunkAAD(e.chunkIdx)
		e.out = e.gcm.Seal(nil, nonce[:], e.plainBuf[:n], aad[:])
		e.outOff = 0
		e.chunkIdx++
		e.wroteAny = true
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			e.eof = true
		}
	}
	n := copy(p, e.out[e.outOff:])
	e.outOff += n
	return n, nil
}

// Segment describes one independently encrypted FBSE stream concatenated into a
// single backing file (1 segment for single-PUT/SSE-S3, N segments for SSE-C multipart).
type Segment struct {
	PlainOffset  int64
	PlainSize    int64
	CipherOffset int64
	CipherSize   int64
}

type segmentMeta struct {
	Segment
	chunkSize int64
	baseNonce [12]byte
}

type decryptReadSeeker struct {
	src       io.ReadSeekCloser
	gcm       cipher.AEAD
	segments  []segmentMeta
	plainSize int64
	pos       int64

	cachedSeg   int
	cachedChunk int64
	cachedPlain []byte
}

// OpenDecrypt opens a single-stream encrypted backing file for random-access reads.
func OpenDecrypt(src io.ReadSeekCloser, key []byte, plainSize int64) (io.ReadSeekCloser, error) {
	cipherSize, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	return OpenDecryptSegments(src, key, []Segment{{
		PlainOffset:  0,
		PlainSize:    plainSize,
		CipherOffset: 0,
		CipherSize:   cipherSize,
	}})
}

// OpenDecryptSegments opens one or more concatenated FBSE streams for random-access reads.
func OpenDecryptSegments(src io.ReadSeekCloser, key []byte, segments []Segment) (io.ReadSeekCloser, error) {
	if len(key) != 32 {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, ErrCorruptStream
	}

	metas := make([]segmentMeta, 0, len(segments))
	var totalPlain int64
	for _, seg := range segments {
		if _, err := src.Seek(seg.CipherOffset, io.SeekStart); err != nil {
			return nil, err
		}
		var hdr [headerSize]byte
		if _, err := io.ReadFull(src, hdr[:]); err != nil {
			return nil, ErrCorruptStream
		}
		if [4]byte(hdr[0:4]) != magicBytes || hdr[4] != formatVersion {
			return nil, ErrCorruptStream
		}
		cs := int64(binary.BigEndian.Uint32(hdr[5:9]))
		if cs <= 0 || cs > 4<<20 {
			return nil, ErrCorruptStream
		}
		var base [12]byte
		copy(base[:], hdr[9:21])
		metas = append(metas, segmentMeta{
			Segment:   seg,
			chunkSize: cs,
			baseNonce: base,
		})
		totalPlain += seg.PlainSize
	}

	d := &decryptReadSeeker{
		src:         src,
		gcm:         gcm,
		segments:    metas,
		plainSize:   totalPlain,
		cachedSeg:   -1,
		cachedChunk: -1,
	}
	// Authenticate chunk 0 of segment 0 immediately so wrong SSE-C keys fail before HTTP 200.
	if _, err := d.loadChunk(0, 0); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *decryptReadSeeker) loadChunk(segIdx int, chunkIdx int64) ([]byte, error) {
	if d.cachedSeg == segIdx && d.cachedChunk == chunkIdx {
		return d.cachedPlain, nil
	}
	seg := d.segments[segIdx]
	var plainChunkLen int64
	if seg.PlainSize == 0 {
		plainChunkLen = 0
	} else {
		remaining := seg.PlainSize - chunkIdx*seg.chunkSize
		if remaining <= 0 {
			return nil, io.EOF
		}
		plainChunkLen = min(remaining, seg.chunkSize)
	}
	cipherChunkLen := plainChunkLen + gcmTagSize
	cipherOff := seg.CipherOffset + headerSize + chunkIdx*(seg.chunkSize+gcmTagSize)
	if cipherOff+cipherChunkLen > seg.CipherOffset+seg.CipherSize {
		return nil, ErrCorruptStream
	}
	if _, err := d.src.Seek(cipherOff, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, cipherChunkLen)
	if _, err := io.ReadFull(d.src, buf); err != nil {
		return nil, ErrCorruptStream
	}
	nonce := chunkNonce(seg.baseNonce, uint64(chunkIdx))
	aad := chunkAAD(uint64(chunkIdx))
	plain, err := d.gcm.Open(nil, nonce[:], buf, aad[:])
	if err != nil {
		return nil, ErrDecryptFailed
	}
	d.cachedSeg = segIdx
	d.cachedChunk = chunkIdx
	d.cachedPlain = plain
	return plain, nil
}

func (d *decryptReadSeeker) Read(p []byte) (int, error) {
	if d.pos >= d.plainSize {
		return 0, io.EOF
	}
	total := 0
	for total < len(p) && d.pos < d.plainSize {
		segIdx := -1
		for i, seg := range d.segments {
			if d.pos >= seg.PlainOffset && d.pos < seg.PlainOffset+seg.PlainSize {
				segIdx = i
				break
			}
		}
		if segIdx < 0 {
			return total, io.EOF
		}
		seg := d.segments[segIdx]
		rel := d.pos - seg.PlainOffset
		chunkIdx := rel / seg.chunkSize
		inChunk := rel % seg.chunkSize
		plain, err := d.loadChunk(segIdx, chunkIdx)
		if err != nil {
			return total, err
		}
		n := copy(p[total:], plain[inChunk:])
		total += n
		d.pos += int64(n)
	}
	return total, nil
}

func (d *decryptReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = d.pos + offset
	case io.SeekEnd:
		target = d.plainSize + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if target < 0 {
		return 0, errors.New("negative seek position")
	}
	d.pos = target
	return d.pos, nil
}

func (d *decryptReadSeeker) Close() error {
	return d.src.Close()
}
