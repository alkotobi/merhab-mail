package opencode

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

func findOpencode(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("opencode binary not on PATH")
	}
	return bin
}

// TestServerLifecycle spawns a real `opencode serve` in a temp project and
// exercises the non-model parts of the API: health, sessions, pending lists,
// the event stream, directory restart, and shutdown.
func TestServerLifecycle(t *testing.T) {
	bin := findOpencode(t)
	dirA := t.TempDir()
	dirB := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	srv := NewServer(bin, dirA)
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Close()
	if !srv.Healthy() {
		t.Fatal("server not healthy after Start")
	}

	events := make(chan SSEEvent, 256)
	connected := make(chan struct{}, 1)
	stream := &Stream{
		BaseURL: srv.BaseURL,
		OnConnect: func() {
			select {
			case connected <- struct{}{}:
			default:
			}
		},
		OnEvent: func(ev SSEEvent) {
			select {
			case events <- ev:
			default:
			}
		},
	}
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	go stream.Run(streamCtx)

	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("SSE stream did not connect")
	}

	sess, err := srv.CreateSession(ctx, "lifecycle-test")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ID == "" {
		t.Fatal("CreateSession returned empty id")
	}
	if sess.Title != "lifecycle-test" {
		t.Fatalf("CreateSession title = %q, want lifecycle-test", sess.Title)
	}

	waitForEvent := func(want string, timeout time.Duration) {
		t.Helper()
		deadline := time.After(timeout)
		for {
			select {
			case ev := <-events:
				if ev.Type == want {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s event", want)
			}
		}
	}
	waitForEvent("session.created", 10*time.Second)

	if qs, err := srv.PendingQuestions(ctx); err != nil || len(qs) != 0 {
		t.Fatalf("PendingQuestions = %v, %v; want empty", qs, err)
	}
	if ps, err := srv.PendingPermissions(ctx); err != nil || len(ps) != 0 {
		t.Fatalf("PendingPermissions = %v, %v; want empty", ps, err)
	}

	// Restart in a second directory; the same port must keep working.
	if err := srv.SetDir(ctx, dirB); err != nil {
		t.Fatalf("SetDir: %v", err)
	}
	if !srv.Healthy() {
		t.Fatal("server not healthy after SetDir")
	}
	if got := srv.Dir(); got != dirB {
		t.Fatalf("Dir() = %q, want %q", got, dirB)
	}
	if _, err := srv.CreateSession(ctx, "after-restart"); err != nil {
		t.Fatalf("CreateSession after restart: %v", err)
	}

	srv.Close()
	if srv.Healthy() {
		t.Fatal("server still healthy after Close")
	}
}

// TestServerQuestionRoundTrip drives one real `question` tool interaction
// through the Go client: prompt → question.asked → ReplyQuestion →
// question.replied. Gated on BRAINCHAT_LIVE.
func TestServerQuestionRoundTrip(t *testing.T) {
	if os.Getenv("BRAINCHAT_LIVE") == "" {
		t.Skip("set BRAINCHAT_LIVE=1 to run live model tests")
	}
	bin := findOpencode(t)
	dir := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	srv := NewServer(bin, dir)
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Close()

	sess, err := srv.CreateSession(ctx, "question-roundtrip")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	prompt := "Use the question tool to ask me for my favorite color. " +
		"Explain that it will pick a theme. Give exactly two options: " +
		"\"Blue (cool)\" and \"Red (warm)\". Then wait for the answer."
	if err := srv.Prompt(ctx, sess.ID, []Part{{Type: "text", Text: prompt}}, "", "", ""); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	events := make(chan SSEEvent, 512)
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	stream := &Stream{BaseURL: srv.BaseURL, OnEvent: func(ev SSEEvent) { events <- ev }}
	go stream.Run(streamCtx)

	deadline := time.After(2 * time.Minute)
	var asked QuestionAsk
	for asked.ID == "" {
		select {
		case ev := <-events:
			if ev.Type != "question.asked" {
				continue
			}
			if err := json.Unmarshal(ev.Properties, &asked); err != nil {
				t.Fatalf("decode question.asked: %v", err)
			}
		case <-deadline:
			t.Fatal("timed out waiting for question.asked")
		}
	}
	if len(asked.Questions) == 0 {
		t.Fatal("question.asked carries no questions")
	}
	labels := map[string]bool{}
	for _, opt := range asked.Questions[0].Options {
		labels[opt.Label] = true
	}
	if !labels["Blue (cool)"] || !labels["Red (warm)"] {
		t.Fatalf("unexpected options: %+v", asked.Questions[0].Options)
	}

	if err := srv.ReplyQuestion(ctx, asked.ID, [][]string{{"Blue (cool)"}}); err != nil {
		t.Fatalf("ReplyQuestion: %v", err)
	}

	for {
		select {
		case ev := <-events:
			if ev.Type != "question.replied" {
				continue
			}
			var rep struct {
				RequestID string     `json:"requestID"`
				Answers   [][]string `json:"answers"`
			}
			if err := json.Unmarshal(ev.Properties, &rep); err != nil {
				t.Fatalf("decode question.replied: %v", err)
			}
			if rep.RequestID != asked.ID {
				t.Fatalf("question.replied requestID = %q, want %q", rep.RequestID, asked.ID)
			}
			if len(rep.Answers) != 1 || len(rep.Answers[0]) != 1 || rep.Answers[0][0] != "Blue (cool)" {
				t.Fatalf("question.replied answers = %v", rep.Answers)
			}
			return
		case <-deadline:
			t.Fatal("timed out waiting for question.replied")
		}
	}
}

// TestServerSystemField verifies that prompt_async accepts the `system` field
// (the hidden AGENTS.md instruction rides in it). It runs one real prompt
// unless BRAINCHAT_LIVE is unset.
func TestServerSystemField(t *testing.T) {
	if os.Getenv("BRAINCHAT_LIVE") == "" {
		t.Skip("set BRAINCHAT_LIVE=1 to run live model tests")
	}
	bin := findOpencode(t)
	dir := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	srv := NewServer(bin, dir)
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Close()

	sess, err := srv.CreateSession(ctx, "system-field")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	parts := []Part{{Type: "text", Text: "Reply with exactly: OK"}}
	if err := srv.Prompt(ctx, sess.ID, parts, "You must reply in uppercase.", "", ""); err != nil {
		t.Fatalf("Prompt with system field: %v", err)
	}

	// Drain events until the assistant replies or the turn times out. User
	// message parts echo back over the stream too, so track message roles.
	deadline := time.After(2 * time.Minute)
	events := make(chan SSEEvent, 512)
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	stream := &Stream{BaseURL: srv.BaseURL, OnEvent: func(ev SSEEvent) { events <- ev }}
	go stream.Run(streamCtx)

	roles := map[string]string{}
	for {
		select {
		case ev := <-events:
			switch ev.Type {
			case "message.updated":
				var u struct {
					Info struct {
						ID   string `json:"id"`
						Role string `json:"role"`
					} `json:"info"`
				}
				if json.Unmarshal(ev.Properties, &u) == nil && u.Info.ID != "" {
					roles[u.Info.ID] = u.Info.Role
				}
			case "message.part.updated":
				var p struct {
					Part struct {
						MessageID string `json:"messageID"`
						Type      string `json:"type"`
						Text      string `json:"text"`
					} `json:"part"`
				}
				if json.Unmarshal(ev.Properties, &p) != nil || p.Part.Type != "text" {
					continue
				}
				if roles[p.Part.MessageID] != "assistant" || p.Part.Text == "" {
					continue
				}
				if p.Part.Text != "OK" {
					t.Errorf("system field not applied: reply = %q, want OK", p.Part.Text)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for assistant reply")
		}
	}
}
