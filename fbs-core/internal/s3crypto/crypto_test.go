package s3crypto

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type bytesReadSeekCloser struct {
	*bytes.Reader
}

func (bytesReadSeekCloser) Close() error { return nil }

func TestEncryptDecryptSeekAndEmpty(t *testing.T) {
	key, err := GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, _ := GenerateDEK()

	// Test multi-chunk payload (~180 KiB) with random-access Range seek.
	plain := bytes.Repeat([]byte("0123456789abcdef"), 12000) // 192,000 bytes (> 2 chunks)
	encReader, err := NewEncryptReader(bytes.NewReader(plain), key)
	if err != nil {
		t.Fatal(err)
	}
	cipherBytes, err := io.ReadAll(encReader)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cipherBytes, []byte("0123456789abcdef")) {
		t.Fatal("ciphertext contains plaintext")
	}

	// Wrong key must fail on OpenDecrypt.
	if _, err := OpenDecrypt(bytesReadSeekCloser{bytes.NewReader(cipherBytes)}, wrongKey, int64(len(plain))); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("wrong key err = %v, want ErrDecryptFailed", err)
	}

	// Full read matches plaintext.
	dec, err := OpenDecrypt(bytesReadSeekCloser{bytes.NewReader(cipherBytes)}, key, int64(len(plain)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(dec)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("full decrypt mismatch: err=%v len=%d", err, len(got))
	}

	// Seek across chunk boundary (around 64 KiB - 10 to 64 KiB + 50).
	if _, err := dec.Seek(DefaultChunkSize-10, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	slice := make([]byte, 60)
	if _, err := io.ReadFull(dec, slice); err != nil {
		t.Fatal(err)
	}
	wantSlice := plain[DefaultChunkSize-10 : DefaultChunkSize+50]
	if !bytes.Equal(slice, wantSlice) {
		t.Fatalf("seek slice mismatch: got %q want %q", slice, wantSlice)
	}

	// Empty object round-trip and wrong-key rejection.
	emptyEnc, _ := NewEncryptReader(bytes.NewReader(nil), key)
	emptyCipher, _ := io.ReadAll(emptyEnc)
	if _, err := OpenDecrypt(bytesReadSeekCloser{bytes.NewReader(emptyCipher)}, wrongKey, 0); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("empty wrong key err = %v", err)
	}
	emptyDec, err := OpenDecrypt(bytesReadSeekCloser{bytes.NewReader(emptyCipher)}, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	emptyGot, err := io.ReadAll(emptyDec)
	if err != nil || len(emptyGot) != 0 {
		t.Fatalf("empty decrypt = %d %v", len(emptyGot), err)
	}
}

func TestWrapUnwrapDEKAndMultipartSegments(t *testing.T) {
	kek, _ := GenerateDEK()
	dek, _ := GenerateDEK()
	wrapped, err := WrapKey(kek, dek)
	if err != nil {
		t.Fatal(err)
	}
	unwrapped, err := UnwrapKey(kek, wrapped)
	if err != nil || !bytes.Equal(unwrapped, dek) {
		t.Fatalf("unwrap mismatch: err=%v", err)
	}

	// Concatenate two independently encrypted segments (simulating SSE-C multipart).
	part1 := bytes.Repeat([]byte("A"), 70000)
	part2 := bytes.Repeat([]byte("B"), 20000)
	r1, _ := NewEncryptReader(bytes.NewReader(part1), dek)
	c1, _ := io.ReadAll(r1)
	r2, _ := NewEncryptReader(bytes.NewReader(part2), dek)
	c2, _ := io.ReadAll(r2)
	joined := append(c1, c2...)

	dec, err := OpenDecryptSegments(bytesReadSeekCloser{bytes.NewReader(joined)}, dek, []Segment{
		{PlainOffset: 0, PlainSize: int64(len(part1)), CipherOffset: 0, CipherSize: int64(len(c1))},
		{PlainOffset: int64(len(part1)), PlainSize: int64(len(part2)), CipherOffset: int64(len(c1)), CipherSize: int64(len(c2))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dec.Seek(69990, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	cross := make([]byte, 20)
	if _, err := io.ReadFull(dec, cross); err != nil {
		t.Fatal(err)
	}
	if string(cross) != "AAAAAAAAAABBBBBBBBBB" {
		t.Fatalf("cross-segment read = %q", cross)
	}
}
