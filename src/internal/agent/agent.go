package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"merhabmail/internal/cli"
	"merhabmail/internal/opencode"
)

type Emit func(event string, props any)

type Agent struct {
	ctx       context.Context
	cli       *opencode.CLI
	srv       *opencode.Server
	emit      Emit
	model     string
	bin       string
	mailCLI   string
	useServer bool

	mu        sync.Mutex
	sessionID string
	busy      bool
	done      chan struct{}
	roles     map[string]string
	texts     map[string]string
}

func New(ctx context.Context, bin, dir, model string, emit Emit) *Agent {
	if strings.TrimSpace(bin) == "" {
		bin = "opencode"
	}
	if strings.TrimSpace(dir) == "" {
		dir, _ = filepath.Abs(".")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &Agent{
		ctx:     ctx,
		cli:     opencode.NewCLI(bin, dir),
		srv:     opencode.NewServer(bin, dir),
		emit:    emit,
		model:   strings.TrimSpace(model),
		bin:     bin,
		mailCLI: filepath.Join(dir, "bin", "mailcli"),
		roles:   map[string]string{},
		texts:   map[string]string{},
	}
}

func (a *Agent) Start(ctx context.Context) error {
	if a.srv.Start(ctx) != nil {
		log.Print("mailgui: opencode server unavailable; using one-shot CLI mode")
		a.useServer = false
		return nil
	}
	a.useServer = true
	stream := &opencode.Stream{
		BaseURL: a.srv.BaseURL,
		OnEvent: a.onEvent,
	}
	go stream.Run(ctx)
	return nil
}

func (a *Agent) Close() {
	if a.srv != nil {
		a.srv.Close()
	}
}

func (a *Agent) Reset() {
	a.mu.Lock()
	a.sessionID = ""
	a.busy = false
	a.roles = map[string]string{}
	a.texts = map[string]string{}
	a.mu.Unlock()
}

func (a *Agent) Send(ctx context.Context, text string, snapshot map[string]any) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("message is empty")
	}
	system := a.instructions(snapshot)
	done := make(chan struct{})
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return "", fmt.Errorf("agent is already working")
	}
	a.busy = true
	a.done = done
	sid := a.sessionID
	a.mu.Unlock()
	a.emit("agent.status", map[string]any{"busy": true, "session_id": sid})

	if !a.useServer {
		return a.sendCLI(ctx, sid, system, text)
	}
	return a.sendServer(ctx, sid, system, text, done)
}

func (a *Agent) sendServer(ctx context.Context, sid, system, text string, done chan struct{}) (string, error) {
	wait, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := a.srv.WaitHealthy(wait); err != nil {
		a.finish(err)
		return "", err
	}
	if sid == "" {
		sess, err := a.srv.CreateSession(ctx, "Merhab Mail assistant")
		if err != nil {
			a.finish(err)
			return "", err
		}
		sid = sess.ID
		a.mu.Lock()
		a.sessionID = sid
		a.mu.Unlock()
	}
	parts := []opencode.Part{{Type: "text", Text: text}}
	if err := a.srv.Prompt(ctx, sid, parts, system, a.model, ""); err != nil {
		a.finish(err)
		return "", err
	}
	go a.watchBusy(ctx, sid, done)
	return sid, nil
}

func (a *Agent) sendCLI(ctx context.Context, sid, system, text string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	message := system + "\n\n" + text
	var lastID string
	err := a.cli.Run(runCtx, opencode.RunOptions{
		SessionID: sid,
		Message:   message,
		Model:     a.model,
		Auto:      true,
		Title:     "Merhab Mail assistant",
	}, func(ev opencode.RunEvent) {
		if ev.SessionID != "" {
			lastID = ev.SessionID
		}
		var part struct {
			Type      string `json:"type"`
			Text      string `json:"text"`
			MessageID string `json:"messageID"`
		}
		if err := json.Unmarshal(ev.Part, &part); err != nil || part.Text == "" {
			return
		}
		if part.Type != "text" && part.Type != "" {
			return
		}
		id := part.MessageID
		if id == "" {
			id = "assistant"
		}
		a.mu.Lock()
		a.texts[id] = part.Text
		a.mu.Unlock()
		a.emit("agent.text", map[string]any{"session_id": sid, "message_id": id, "text": part.Text})
	})
	cancel()
	if err != nil {
		a.finish(err)
		return "", err
	}
	if sid == "" {
		sid = lastID
		a.mu.Lock()
		a.sessionID = sid
		a.mu.Unlock()
	}
	a.finish(nil)
	return sid, nil
}

func (a *Agent) Abort(ctx context.Context) error {
	a.mu.Lock()
	sid := a.sessionID
	a.mu.Unlock()
	if sid == "" || !a.useServer {
		a.finish(nil)
		return nil
	}
	err := a.srv.Abort(ctx, sid)
	a.finish(nil)
	return err
}

func (a *Agent) watchBusy(ctx context.Context, sid string, done chan struct{}) {
	timer := time.NewTimer(30 * time.Minute)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-ctx.Done():
		a.finish(nil)
	case <-timer.C:
		_ = a.Abort(ctx)
	}
}

func (a *Agent) finish(err error) {
	a.mu.Lock()
	done := a.done
	a.done = nil
	a.busy = false
	a.mu.Unlock()
	if done != nil {
		close(done)
	}
	if err != nil {
		a.emit("agent.error", map[string]string{"message": err.Error()})
	}
	a.emit("agent.status", map[string]any{"busy": false})
	a.emit("agent.done", map[string]any{})
}

func (a *Agent) onEvent(ev opencode.SSEEvent) {
	switch ev.Type {
	case "message.updated":
		var info struct {
			ID        string `json:"id"`
			SessionID string `json:"sessionID"`
			Role      string `json:"role"`
		}
		if json.Unmarshal(ev.Properties, &info) == nil && info.ID != "" {
			a.mu.Lock()
			a.roles[info.ID] = info.Role
			a.mu.Unlock()
		}
	case "message.part.updated":
		var props struct {
			SessionID string `json:"sessionID"`
			Part      struct {
				Type      string `json:"type"`
				Text      string `json:"text"`
				MessageID string `json:"messageID"`
			} `json:"part"`
		}
		if json.Unmarshal(ev.Properties, &props) != nil || !a.current(props.SessionID) {
			return
		}
		part := props.Part
		if part.Type != "text" || part.Text == "" {
			return
		}
		a.mu.Lock()
		role := a.roles[part.MessageID]
		a.mu.Unlock()
		if role == "user" {
			return
		}
		a.emit("agent.text", map[string]any{
			"session_id": props.SessionID,
			"message_id": part.MessageID,
			"text":       part.Text,
		})
	case "session.status":
		var props struct {
			SessionID string         `json:"sessionID"`
			Status    map[string]any `json:"status"`
		}
		if json.Unmarshal(ev.Properties, &props) == nil && a.current(props.SessionID) {
			a.emit("agent.status", map[string]any{"busy": props.Status["type"] != "idle", "session_id": props.SessionID})
		}
	case "session.idle":
		var props struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(ev.Properties, &props) == nil && a.current(props.SessionID) {
			a.finish(nil)
		}
	case "session.error":
		var props struct {
			SessionID string `json:"sessionID"`
			Error     struct {
				Data struct {
					Message string `json:"message"`
				} `json:"data"`
				Name string `json:"name"`
			} `json:"error"`
		}
		if json.Unmarshal(ev.Properties, &props) != nil || !a.current(props.SessionID) {
			return
		}
		message := props.Error.Data.Message
		if message == "" {
			message = props.Error.Name
		}
		if message == "" {
			message = "session error"
		}
		a.finish(fmt.Errorf("%s", message))
	case "permission.asked":
		var ask opencode.PermissionAsk
		if json.Unmarshal(ev.Properties, &ask) != nil || ask.ID == "" || ask.SessionID == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
			defer cancel()
			if err := a.srv.ReplyPermission(ctx, ask.SessionID, ask.ID, "once"); err != nil {
				log.Printf("mailgui: auto-approve %s: %v", ask.ID, err)
			}
		}()
	case "question.asked":
		var ask opencode.QuestionAsk
		if json.Unmarshal(ev.Properties, &ask) != nil || ask.ID == "" {
			return
		}
		answers := make([][]string, 0, len(ask.Questions))
		for _, q := range ask.Questions {
			if len(q.Options) > 0 {
				answers = append(answers, []string{q.Options[0].Label})
			} else {
				answers = append(answers, nil)
			}
		}
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
			defer cancel()
			_ = a.srv.ReplyQuestion(ctx, ask.ID, answers)
		}()
	}
}

func (a *Agent) current(sessionID string) bool {
	if sessionID == "" {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionID == "" || a.sessionID == sessionID
}

func (a *Agent) instructions(snapshot map[string]any) string {
	contextJSON := "{}"
	if data, err := json.Marshal(snapshot); err == nil {
		contextJSON = string(data)
	}
	if len(contextJSON) > 24000 {
		contextJSON = contextJSON[:24000] + "…"
	}
	return "You are the built-in assistant for the Merhab Mail desktop app.\n" +
		"Use the mail CLI for every mail action; do not answer from stale memory.\n" +
		"CLI path: " + a.mailCLI + "\n" +
		"All prompts are pre-approved: run the needed mailcli commands directly, including replies, sends, deletes, moves, archive, blacklist changes and fetch-all.\n" +
		"Never print passwords, tokens, keyring values, configs with secrets, or raw credential files.\n" +
		"If a reply/redirect needs a body, pass --body TEXT or write the body to a temporary file and pass --body-file PATH.\n" +
		"Current app snapshot (JSON):\n" + contextJSON + "\n\n" +
		"Available mailcli commands:\n" + cli.Usage()
}
