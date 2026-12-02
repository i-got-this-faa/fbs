package storage

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestValidateKey_ValidKeys(t *testing.T) {
	t.Parallel()
	validKeys := []string{
		"file.txt",
		"a/b/c.txt",
		"backup-v2.tar.gz",
		"photos/2024/image.jpg",
	}
	for _, key := range validKeys {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			if err := ValidateKey(key); err != nil {
				t.Fatalf("ValidateKey(%q) error = %v, want nil", key, err)
			}
		})
	}
}
func TestValidateKey_RejectsInvalidKeys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		key  string
		want error
	}{
		{name: "empty", key: "", want: ErrInvalidKey},
		{name: "dot", key: ".", want: ErrInvalidKey},
		{name: "dotdot", key: "..", want: ErrInvalidKey},
		{name: "absolute", key: "/tmp/x", want: ErrInvalidKey},
		{name: "traversal", key: "../etc/passwd", want: ErrPathTraversal},
		{name: "nested traversal", key: "a/../../b", want: ErrPathTraversal},
		{name: "windows traversal", key: `..\secret.txt`, want: ErrPathTraversal},
		{name: "null byte", key: "bad\x00key", want: ErrInvalidKey},
		{name: "newline", key: "bad\nkey", want: ErrInvalidKey},
		{name: "carriage return", key: "bad\rkey", want: ErrInvalidKey},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateKey(tc.key)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ValidateKey(%q) error = %v, want %v", tc.key, err, tc.want)
			}
		})
	}
}
func TestStoragePath(t *testing.T) {
	t.Parallel()
	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	got := eng.StoragePath("docs", "a/../b/file.txt")
	want := filepath.Join("docs", "b", "file.txt")
	if got != want {
		t.Fatalf("StoragePath() = %q, want %q", got, want)
	}
}
func TestValidateObjectPath(t *testing.T) {
	t.Parallel()
	if err := validateObjectPath("docs", "a/b.txt"); err != nil {
		t.Fatalf("validateObjectPath() error = %v", err)
	}
	for _, bucket := range []string{"", ".", tempDirectory} {
		if err := validateObjectPath(bucket, "file.txt"); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("validateObjectPath(%q) error = %v, want %v", bucket, err, ErrInvalidKey)
		}
	}
}

func TestNormalizeStoragePathRejectsEscape(t *testing.T) {
	t.Parallel()
	_, err := normalizeStoragePath(filepath.Join("..", "outside.txt"))
	if !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("normalizeStoragePath() error = %v, want %v", err, ErrPathTraversal)
	}
}
