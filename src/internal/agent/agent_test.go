package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"merhabmail/internal/opencode"
	"merhabmail/internal/registry"
)

type emittedEvent struct {
	name  string
	props any
}

func TestInstructionsIncludeCLIAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	a := New(context.Background(), "opencode", dir, "", func(string, any) {})
	text := a.instructions(context.Background(), map[string]any{"active_uid": 7, "preview": "hello"})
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

type fakeStore struct {
	memories []registry.Memory
	tools    []registry.CustomTool
}

func (f fakeStore) EffectiveMemories(_ context.Context, _, _ string) ([]registry.Memory, error) {
	return f.memories, nil
}

func (f fakeStore) CustomTools(_ context.Context) ([]registry.CustomTool, error) {
	return f.tools, nil
}

func TestInstructionsInjectMemoryAndTools(t *testing.T) {
	a := New(context.Background(), "opencode", t.TempDir(), "", func(string, any) {})
	a.SetStore(fakeStore{
		memories: []registry.Memory{
			{ID: 1, Scope: registry.MemoryScopeGeneral, Text: "Use a formal tone"},
			{ID: 2, Scope: registry.MemoryScopeFolder, AccountID: "acct", Folder: "INBOX", Text: "Call the boss Sir"},
		},
		tools: []registry.CustomTool{
			{Name: "summarize", Description: "Summarize mail", ScriptPath: "/tmp/summarize.sh", Enabled: true},
			{Name: "hidden", Description: "disabled", ScriptPath: "/tmp/hidden.sh", Enabled: false},
		},
	})
	text := a.instructions(context.Background(), map[string]any{
		"status": map[string]any{"account_id": "acct", "mailbox": "INBOX"},
	})
	if !strings.Contains(text, "Use a formal tone") || !strings.Contains(text, "Call the boss Sir") {
		t.Fatalf("instructions missing memories: %s", text)
	}
	if !strings.Contains(text, "folder:acct/INBOX") {
		t.Fatalf("instructions missing scope label: %s", text)
	}
	if !strings.Contains(text, "summarize") || strings.Contains(text, "hidden") {
		t.Fatalf("instructions tool section wrong: %s", text)
	}
	if !strings.Contains(text, "Memory policy") {
		t.Fatal("instructions missing memory policy")
	}
}

func TestOmissionNoticeOnlyOnChange(t *testing.T) {
	memories := make([]registry.Memory, 0, 60)
	for i := 0; i < 60; i++ {
		memories = append(memories, registry.Memory{ID: int64(i + 1), Scope: registry.MemoryScopeGeneral, Text: "rule"})
	}
	a := New(context.Background(), "opencode", t.TempDir(), "", func(string, any) {})
	a.SetStore(fakeStore{memories: memories})

	first := a.instructions(context.Background(), map[string]any{})
	if !strings.Contains(first, "not shown because of the memory budget") {
		t.Fatal("expected omission notice on first build")
	}
	second := a.instructions(context.Background(), map[string]any{})
	if strings.Contains(second, "not shown because of the memory budget") {
		t.Fatal("omission notice should not repeat without a change")
	}
}

func TestOnEventEmitsQuestionAndPermission(t *testing.T) {
	events := make(chan emittedEvent, 4)
	a := New(context.Background(), "opencode", t.TempDir(), "", func(name string, props any) {
		events <- emittedEvent{name: name, props: props}
	})
	a.onEvent(opencode.SSEEvent{
		Type:       "question.asked",
		Properties: json.RawMessage(`{"id":"q1","sessionID":"s1","questions":[{"question":"Pick one","options":[{"label":"A"}]}]}`),
	})
	a.onEvent(opencode.SSEEvent{
		Type:       "permission.asked",
		Properties: json.RawMessage(`{"id":"p1","sessionID":"s1","permission":"bash","patterns":["rm -rf"]}`),
	})
	got := map[string]map[string]any{}
	for i := 0; i < 2; i++ {
		select {
		case event := <-events:
			props, _ := event.props.(map[string]any)
			got[event.name] = props
		default:
			t.Fatal("missing events")
		}
	}
	if got["agent.question"] == nil || got["agent.question"]["id"] != "q1" {
		t.Fatalf("question event = %#v", got["agent.question"])
	}
	if got["agent.permission"] == nil || got["agent.permission"]["permission"] != "bash" {
		t.Fatalf("permission event = %#v", got["agent.permission"])
	}
}
