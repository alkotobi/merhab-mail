package config

import (
	"path/filepath"
	"testing"
)

func TestPollSecondsAtLeastFiveMinutes(t *testing.T) {
	cfg := &Config{PollSeconds: 60}
	normalizePoll(cfg)
	if cfg.PollSeconds != 300 {
		t.Fatalf("PollSeconds = %d, want 300", cfg.PollSeconds)
	}
}

func TestDBPath(t *testing.T) {
	cfg := &Config{Dir: t.TempDir()}
	want := filepath.Join(cfg.Dir, DefaultDBName)
	if got := cfg.DBPath(); got != want {
		t.Fatalf("DBPath = %q, want %q", got, want)
	}
	t.Setenv(EnvDBPath, "custom.db")
	want, err := filepath.Abs("custom.db")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.DBPath(); got != want {
		t.Fatalf("DBPath override = %q, want %q", got, want)
	}
}
