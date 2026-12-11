package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"merhabmail/internal/config"
)

func testRunner(t *testing.T) (*Runner, *config.Config, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	cfg := &config.Config{
		Host:         config.DefaultHost,
		Port:         config.DefaultPort,
		User:         "u@example.test",
		Mailbox:      config.DefaultMailbox,
		Security:     config.SecurityTLS,
		SMTPHost:     config.DefaultHost,
		SMTPPort:     config.DefaultSMTPPort,
		SMTPSecurity: config.SecurityStartTLS,
		SMTPUser:     "u@example.test",
		Limit:        config.DefaultLimit,
		PreviewBytes: config.DefaultPreview,
		PollSeconds:  config.DefaultPoll,
		Dir:          t.TempDir(),
	}
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	return New(cfg, out, errOut), cfg, out, errOut
}

func TestRunnerMemoryAddListRemove(t *testing.T) {
	ctx := context.Background()
	r, _, out, errOut := testRunner(t)

	if code := r.Run(ctx, []string{"memory", "add", "--scope", "general", "--query", "Keep replies short"}); code != 0 {
		t.Fatalf("add code = %d; out=%s err=%s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := r.Run(ctx, []string{"memory", "list"}); code != 0 {
		t.Fatalf("list code = %d; err=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Keep replies short") {
		t.Fatalf("list missing memory: %s", out.String())
	}
}

func TestRunnerMemoryConflictBlocksWithoutResolve(t *testing.T) {
	ctx := context.Background()
	r, _, out, errOut := testRunner(t)

	if code := r.Run(ctx, []string{"memory", "add", "--scope", "general", "--topic", "tone", "--query", "Use a formal tone"}); code != 0 {
		t.Fatalf("first add code = %d; err=%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code := r.Run(ctx, []string{"memory", "add", "--scope", "general", "--topic", "tone", "--query", "Use a casual tone"})
	if code != 1 {
		t.Fatalf("conflict code = %d, want 1; out=%s", code, out.String())
	}
	if !strings.Contains(out.String(), "conflict") {
		t.Fatalf("expected conflict envelope: %s", out.String())
	}
}

func TestRunnerToolsCreateToggleRemove(t *testing.T) {
	ctx := context.Background()
	r, cfg, out, errOut := testRunner(t)

	source := filepath.Join(t.TempDir(), "greet.sh")
	if err := os.WriteFile(source, []byte("#!/bin/sh\necho hi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := r.Run(ctx, []string{"tools", "create", "--name", "greet", "--script-file", source, "--description", "Say hi"}); code != 0 {
		t.Fatalf("create code = %d; out=%s err=%s", code, out.String(), errOut.String())
	}
	script := filepath.Join(cfg.ToolsDir(), "greet")
	if info, err := os.Stat(script); err != nil || info.IsDir() {
		t.Fatalf("script missing at %s: %v", script, err)
	}
	out.Reset()
	if code := r.Run(ctx, []string{"tools", "disable", "greet"}); code != 0 {
		t.Fatalf("disable code = %d; err=%s", code, errOut.String())
	}
	out.Reset()
	if code := r.Run(ctx, []string{"tools", "remove", "greet"}); code != 0 {
		t.Fatalf("remove code = %d; err=%s", code, errOut.String())
	}
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Fatalf("expected script removed, err=%v", err)
	}
}

func TestRunnerToolsCreateRefusesDuplicate(t *testing.T) {
	ctx := context.Background()
	r, _, out, errOut := testRunner(t)

	source := filepath.Join(t.TempDir(), "x.sh")
	if err := os.WriteFile(source, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := r.Run(ctx, []string{"tools", "create", "--name", "dupe", "--script-file", source}); code != 0 {
		t.Fatalf("first create code = %d; err=%s", code, errOut.String())
	}
	out.Reset()
	if code := r.Run(ctx, []string{"tools", "create", "--name", "dupe", "--script-file", source}); code != 1 {
		t.Fatalf("duplicate create code = %d, want 1; out=%s", code, out.String())
	}
}
