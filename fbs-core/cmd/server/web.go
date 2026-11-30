package main

import (
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	appmiddleware "github.com/i-got-this-faa/fbs/fbs-core/internal/http/middleware"
)

// newWebHandler serves a prebuilt static SPA (fbs-web) with index.html
// fallback for client-side routes. Missing files under /_app/ return 404
// rather than HTML so broken asset fetches fail cleanly.
func newWebHandler(webDir string, logger *slog.Logger) (http.Handler, error) {
	info, err := os.Stat(webDir)
	if err != nil {
		return nil, fmt.Errorf("stat web dir %q: %w", webDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("web dir %q is not a directory", webDir)
	}
	indexPath := filepath.Join(webDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		return nil, fmt.Errorf("web dir %q missing index.html: %w", webDir, err)
	}

	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	rootFS := os.DirFS(webDir)
	fileServer := http.FileServer(http.FS(rootFS))

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath != "" {
			if stat, err := fs.Stat(rootFS, cleanPath); err == nil && !stat.IsDir() {
				if strings.HasPrefix(cleanPath, "_app/immutable/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(cleanPath, "_app/") {
				http.NotFound(w, r)
				return
			}
		}

		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, indexPath)
	})

	return appmiddleware.Logging(logger)(appmiddleware.Recovery(logger)(handler)), nil
}
