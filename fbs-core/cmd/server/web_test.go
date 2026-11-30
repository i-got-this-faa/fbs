package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
)

func TestNewWebHandlerServesAssetsAndSPAFallback(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "index.html"), "<!doctype html><html><body>fbs-web</body></html>")
	mustWriteFile(t, filepath.Join(dir, "robots.txt"), "User-agent: *\n")
	mustWriteFile(t, filepath.Join(dir, "_app", "immutable", "chunk.js"), "console.log('ok');")

	handler, err := newWebHandler(dir, nil)
	if err != nil {
		t.Fatalf("newWebHandler: %v", err)
	}

	tests := []struct {
		name         string
		method       string
		path         string
		wantStatus   int
		wantBody     string
		wantCacheCtl string
	}{
		{
			name:         "root serves index.html",
			method:       http.MethodGet,
			path:         "/",
			wantStatus:   http.StatusOK,
			wantBody:     "<!doctype html><html><body>fbs-web</body></html>",
			wantCacheCtl: "no-cache",
		},
		{
			name:         "nested SPA route falls back to index.html",
			method:       http.MethodGet,
			path:         "/app/buckets/photos",
			wantStatus:   http.StatusOK,
			wantBody:     "<!doctype html><html><body>fbs-web</body></html>",
			wantCacheCtl: "no-cache",
		},
		{
			name:       "static file served directly",
			method:     http.MethodGet,
			path:       "/robots.txt",
			wantStatus: http.StatusOK,
			wantBody:   "User-agent: *\n",
		},
		{
			name:         "immutable asset gets long cache header",
			method:       http.MethodGet,
			path:         "/_app/immutable/chunk.js",
			wantStatus:   http.StatusOK,
			wantBody:     "console.log('ok');",
			wantCacheCtl: "public, max-age=31536000, immutable",
		},
		{
			name:       "missing app asset returns 404",
			method:     http.MethodGet,
			path:       "/_app/immutable/missing.js",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "POST is rejected with 405",
			method:     http.MethodPost,
			path:       "/",
			wantStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.wantBody)
			}
			if tc.wantCacheCtl != "" && rec.Header().Get("Cache-Control") != tc.wantCacheCtl {
				t.Fatalf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tc.wantCacheCtl)
			}
		})
	}
}

func TestNewWebHandlerRequiresIndexHTML(t *testing.T) {
	if _, err := newWebHandler(t.TempDir(), nil); err == nil {
		t.Fatal("expected error when index.html is missing")
	}
}

func TestServeRunsDualAPIAndWebListeners(t *testing.T) {
	webDir := t.TempDir()
	mustWriteFile(t, filepath.Join(webDir, "index.html"), "<html>web-ok</html>")

	cfg := config.Default()
	cfg.HTTPAddr = findFreePort(t)
	cfg.WebAddr = findFreePort(t)
	cfg.WebDir = webDir
	cfg.ShutdownTimeout = time.Second

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	apiHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = io.WriteString(w, "api-ok")
	})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	served := make(chan error, 1)
	go func() {
		served <- serve(ctx, cfg, apiHandler, logger)
	}()

	client := &http.Client{Timeout: 3 * time.Second}
	t.Cleanup(client.CloseIdleConnections)

	probe := &testServerProcess{baseURL: "http://" + cfg.HTTPAddr, client: client, done: make(chan struct{})}
	if err := probe.waitReady(); err != nil {
		t.Fatal(err)
	}

	resp, err := client.Get("http://" + cfg.WebAddr + "/app/buckets")
	if err != nil {
		t.Fatalf("GET web console: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read web body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "<html>web-ok</html>" {
		t.Fatalf("web response = (%d, %q), want (200, %q)", resp.StatusCode, string(body), "<html>web-ok</html>")
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not shut down cleanly")
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
