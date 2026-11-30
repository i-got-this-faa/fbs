package config

import (
	"os"
	"strings"
	"testing"
)

func TestValidateWebConsoleSettings(t *testing.T) {
	t.Run("valid paired web addr and dir", func(t *testing.T) {
		cfg := Default()
		cfg.WebAddr = "127.0.0.1:9001"
		cfg.WebDir = "/srv/fbs-web"
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate() unexpected error: %v", err)
		}
	})

	t.Run("web addr without dir fails", func(t *testing.T) {
		cfg := Default()
		cfg.WebAddr = "127.0.0.1:9001"
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "both be set") {
			t.Fatalf("Validate() error = %v, want paired error", err)
		}
	})

	t.Run("web dir without addr fails", func(t *testing.T) {
		cfg := Default()
		cfg.WebDir = "/srv/fbs-web"
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "both be set") {
			t.Fatalf("Validate() error = %v, want paired error", err)
		}
	})

	t.Run("web addr matching http addr fails", func(t *testing.T) {
		cfg := Default()
		cfg.WebAddr = cfg.HTTPAddr
		cfg.WebDir = "/srv/fbs-web"
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "differ from http address") {
			t.Fatalf("Validate() error = %v, want distinct address error", err)
		}
	})
}

func TestLoadWiresWebConsoleEnv(t *testing.T) {
	origArgs := os.Args
	os.Args = []string{"fbs"}
	t.Cleanup(func() { os.Args = origArgs })

	t.Setenv("FBS_WEB_ADDR", "0.0.0.0:9001")
	t.Setenv("FBS_WEB_DIR", "/srv/fbs-web")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.WebAddr != "0.0.0.0:9001" || cfg.WebDir != "/srv/fbs-web" {
		t.Fatalf("Web = (%q, %q), want (%q, %q)", cfg.WebAddr, cfg.WebDir, "0.0.0.0:9001", "/srv/fbs-web")
	}
}
