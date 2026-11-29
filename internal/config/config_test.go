package config

import (
	"os"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	os.Unsetenv("DATABASE_URL")
	os.Unsetenv("HTTP_PORT")
	_, err := Load()
	if err == nil {
		t.Fatal("want error without DATABASE_URL")
	}

	t.Setenv("DATABASE_URL", "postgres:///x")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 8080 || cfg.Workers != 2 || cfg.Lease != 60*time.Second {
		t.Fatalf("bad defaults: %+v", cfg)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres:///x")
	t.Setenv("HTTP_PORT", "9090")
	t.Setenv("WORKERS_COUNT", "5")
	t.Setenv("LEASE_DURATION", "10s")
	t.Setenv("POLL_INTERVAL", "100ms")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 9090 || cfg.Workers != 5 || cfg.Lease != 10*time.Second {
		t.Fatalf("bad overrides: %+v", cfg)
	}
}

func TestLoadInvalidPort(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres:///x")
	t.Setenv("HTTP_PORT", "not-a-number")
	if _, err := Load(); err == nil {
		t.Fatal("want error for bad port")
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/.env"
	os.WriteFile(path, []byte("FOO_TEST=bar\n# comment\nBAZ_TEST='quoted'\n"), 0o600)
	os.Unsetenv("FOO_TEST")
	os.Unsetenv("BAZ_TEST")
	if err := LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FOO_TEST") != "bar" || os.Getenv("BAZ_TEST") != "quoted" {
		t.Fatalf("bad env: FOO=%q BAZ=%q", os.Getenv("FOO_TEST"), os.Getenv("BAZ_TEST"))
	}
}

func TestLoadDotEnvMissing(t *testing.T) {
	if err := LoadDotEnv("/nonexistent/path/.env"); err != nil {
		t.Fatalf("missing .env must be ignored, got %v", err)
	}
}
