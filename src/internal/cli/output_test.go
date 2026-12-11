package cli

import (
	"bytes"
	"context"
	"os"
	"testing"

	"merhabmail/internal/config"
	"merhabmail/internal/mail"
)

func TestWriteJSON(t *testing.T) {
	var out bytes.Buffer
	env := Envelope{OK: true, Data: []mail.Message{{UID: 7, Subject: "hi"}}}
	if err := Write(&out, "json", env); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte(`"uid":7`)) {
		t.Fatalf("unexpected output %s", out.String())
	}
}

func TestWriteNDJSON(t *testing.T) {
	var out bytes.Buffer
	env := Envelope{OK: true, Data: []mail.Message{{UID: 1}, {UID: 2}}}
	if err := Write(&out, "ndjson", env); err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(out.Bytes(), []byte("\n")); got != 2 {
		t.Fatalf("lines = %d, want 2", got)
	}
}

func TestRunnerUsage(t *testing.T) {
	cfg := &config.Config{User: "u@example.test", Dir: t.TempDir()}
	r := New(cfg, &bytes.Buffer{}, &bytes.Buffer{})
	if code := r.Run(context.Background(), nil); code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
}

func TestRunnerStatus(t *testing.T) {
	t.Setenv(config.EnvPassword, "")
	t.Setenv("MERHAB_MAIL_PASSWORD", "")
	_ = os.Unsetenv("MERHAB_MAIL_PASSWORD")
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
	var out bytes.Buffer
	var errOut bytes.Buffer
	r := New(cfg, &out, &errOut)
	if code := r.Run(context.Background(), []string{"status"}); code != 0 {
		t.Fatalf("code = %d, want 0; out=%s err=%s", code, out.String(), errOut.String())
	}
	if !bytes.Contains(out.Bytes(), []byte(`"password_ready":false`)) {
		t.Fatalf("unexpected output %s", out.String())
	}
}
