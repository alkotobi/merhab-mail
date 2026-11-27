package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"merhabmail/internal/opencode"
)

type emittedEvent struct {
	name  string
	props any
}

func TestInstructionsIncludeCLIAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	a := New(context.Background(), "opencode", dir, "", func(string, any) {})
	text := a.instructions(map[string]any{"active_uid": 7, "preview": "hello"})
	wantCLI := filepath.Join(dir, "bin", "mailcli")
	if !strings.Contains(text, wantCLI) {
		t.Fatalf("instructions missing CLI path %q", wantCLI)
	}
	if !strings.Contains(text, `"active_uid":7`) {
		t.Fatal("instructions missing app snapshot")
	}
	if !strings.Contains(text, "reply-send") {
		t.Fatal("instructions missing mailcli usage")
	}
}

func TestOnEventEmitsAssistantText(t *testing.T) {
	events := make(chan emittedEvent, 4)
	a := New(context.Background(), "opencode", t.TempDir(), "", func(name string, props any) {
		events <- emittedEvent{name: name, props: props}
	})
	a.sessionID = "session-1"
	a.onEvent(opencode.SSEEvent{
		Type:       "message.part.updated",
		Properties: json.RawMessage(`{"sessionID":"session-1","part":{"type":"text","text":"found 3 messages","messageID":"msg-1"}}`),
	})

	select {
	case event := <-events:
		if event.name != "agent.text" {
			t.Fatalf("event = %q, want agent.text", event.name)
		}
		props, ok := event.props.(map[string]any)
		if !ok || props["text"] != "found 3 messages" {
			t.Fatalf("props = %#v", event.props)
		}
	default:
		t.Fatal("missing agent.text event")
	}
}

func TestOnEventIgnoresUserParts(t *testing.T) {
	events := make(chan emittedEvent, 4)
	a := New(context.Background(), "opencode", t.TempDir(), "", func(name string, props any) {
		events <- emittedEvent{name: name, props: props}
	})
	a.sessionID = "session-1"
	a.roles["msg-1"] = "user"
	a.onEvent(opencode.SSEEvent{
		Type:       "message.part.updated",
		Properties: json.RawMessage(`{"sessionID":"session-1","part":{"type":"text","text":"prompt","messageID":"msg-1"}}`),
	})

	select {
	case event := <-events:
		t.Fatalf("unexpected event %q", event.name)
	default:
	}
}
