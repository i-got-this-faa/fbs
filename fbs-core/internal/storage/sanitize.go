package storage

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func ValidateKey(key string) error {
	if key == "" {
		return ErrInvalidKey
	}

	if len(key) > 1024 {
		return ErrInvalidKey
	}

	if key == "." || key == ".." {
		return ErrInvalidKey
	}

	if strings.HasPrefix(key, "/") {
		return ErrInvalidKey
	}

	if strings.Contains(key, "\x00") {
		return ErrInvalidKey
	}

	if strings.Contains(key, "\n") || strings.Contains(key, "\r") {
		return ErrInvalidKey
	}

	if containsTraversalSegment(key) {
		return ErrPathTraversal
	}

	if !utf8.ValidString(key) {
		return ErrInvalidKey
	}

	cleaned := filepath.Clean(key)
	if cleaned == "." || cleaned == "" {
		return ErrInvalidKey
	}

	return nil
}

func (e *engine) StoragePath(bucketName, key string) string {
	return filepath.Join(bucketName, filepath.Clean(key))
}

func validateObjectPath(bucketName, key string) error {
	if strings.TrimSpace(bucketName) == "" || bucketName == "." || bucketName == tempDirectory {
		return ErrInvalidKey
	}
	if !filepath.IsLocal(bucketName) || strings.ContainsAny(bucketName, "/\\") {
		return ErrPathTraversal
	}
	return ValidateKey(key)
}

func normalizeStoragePath(storagePath string) (string, error) {
	if strings.TrimSpace(storagePath) == "" {
		return "", ErrInvalidKey
	}
	if filepath.IsAbs(storagePath) {
		return "", ErrInvalidKey
	}
	cleaned := filepath.Clean(storagePath)
	if cleaned == "." || !filepath.IsLocal(cleaned) {
		return "", ErrPathTraversal
	}
	return cleaned, nil
}

func validateUploadID(uploadID string) error {
	if strings.TrimSpace(uploadID) == "" || uploadID == "." {
		return ErrInvalidKey
	}
	if strings.ContainsAny(uploadID, "/\\") {
		return ErrInvalidKey
	}
	if strings.Contains(uploadID, "\x00") || strings.Contains(uploadID, "\n") || strings.Contains(uploadID, "\r") {
		return ErrInvalidKey
	}
	if containsTraversalSegment(uploadID) {
		return ErrPathTraversal
	}
	if !utf8.ValidString(uploadID) {
		return ErrInvalidKey
	}
	return nil
}

func containsTraversalSegment(key string) bool {
	normalized := strings.ReplaceAll(key, "\\", "/")
	for part := range strings.SplitSeq(normalized, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
