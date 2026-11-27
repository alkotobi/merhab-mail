package uiserver

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"merhabmail/static"
)

func TestServesEmbeddedIndex(t *testing.T) {
	s, err := New(static.FS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	resp, err := http.Get(s.URL("index.html"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "Merhab Mail") {
		t.Fatal("index.html did not contain expected title")
	}
}

func TestControlEndpointRequiresToken(t *testing.T) {
	s, err := New(static.FS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	payloads := make(chan map[string]any, 2)
	s.SetControl("secret-token", func(_ context.Context, payload map[string]any) error {
		payloads <- payload
		return nil
	})

	unauthorized, err := http.Post(s.URL("_mail/control"), "application/json", bytes.NewBufferString(`{"action":"changed"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.StatusCode)
	}

	req, err := http.NewRequest(http.MethodPost, s.URL("_mail/control"), bytes.NewBufferString(`{"action":"changed"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", "application/json")
	authorized, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = authorized.Body.Close()
	if authorized.StatusCode != http.StatusOK {
		t.Fatalf("authorized status = %d", authorized.StatusCode)
	}
	select {
	case payload := <-payloads:
		if payload["action"] != "changed" {
			t.Fatalf("payload = %#v", payload)
		}
	default:
		t.Fatal("control handler was not called")
	}
}
