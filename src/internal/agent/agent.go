package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"merhabmail/internal/cli"
	"merhabmail/internal/opencode"
	"merhabmail/internal/registry"
)

type Emit func(event string, props any)

// Store supplies the durable, user-approved memories and custom tools that are
// injected into every prompt. It is implemented by *registry.DB.
type Store interface {
	EffectiveMemories(ctx context.Context, accountID, folder string) ([]registry.Memory, error)
	CustomTools(ctx context.Context) ([]registry.CustomTool, error)
}

type Agent struct {
	ctx       context.Context
	cli       *opencode.CLI
	srv       *opencode.Server
	emit      Emit
	model     string
	bin       string
	mailCLI   string
	useServer bool
	store     Store

	mu        sync.Mutex
	sessionID string
	busy      bool
	done      chan struct{}
	roles     map[string]string
	texts     map[string]string
	omitKey   string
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

// SetStore attaches the durable memory and custom-tool source used to build the
// per-turn prompt. Passing nil disables the memory/tool sections.
func (a *Agent) SetStore(store Store) {
	a.mu.Lock()
	a.store = store
	a.mu.Unlock()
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
	system := a.instructions(ctx, snapshot)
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
		if !a.current(ask.SessionID) {
			return
		}
		a.emit("agent.permission", map[string]any{
			"id":         ask.ID,
			"session_id": ask.SessionID,
			"permission": ask.Permission,
			"patterns":   ask.Patterns,
			"metadata":   ask.Metadata,
			"always":     ask.Always,
		})
	case "question.asked":
		var ask opencode.QuestionAsk
		if json.Unmarshal(ev.Properties, &ask) != nil || ask.ID == "" {
			return
		}
		if !a.current(ask.SessionID) {
			return
		}
		a.emit("agent.question", map[string]any{
			"id":         ask.ID,
			"session_id": ask.SessionID,
			"questions":  ask.Questions,
		})
	}
}

// AnswerQuestion replies to a pending question with one set of selected option
// labels per question, in order.
func (a *Agent) AnswerQuestion(ctx context.Context, questionID string, answers [][]string) error {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return fmt.Errorf("question id is empty")
	}
	if !a.useServer {
		return fmt.Errorf("questions are unavailable in CLI mode")
	}
	return a.srv.ReplyQuestion(ctx, questionID, answers)
}

// RejectQuestion dismisses a pending question request.
func (a *Agent) RejectQuestion(ctx context.Context, questionID string) error {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return fmt.Errorf("question id is empty")
	}
	if !a.useServer {
		return fmt.Errorf("questions are unavailable in CLI mode")
	}
	return a.srv.RejectQuestion(ctx, questionID)
}

// ReplyPermission answers a pending permission with "once", "always" or
// "reject".
func (a *Agent) ReplyPermission(ctx context.Context, sessionID, permissionID, response string) error {
	response = strings.TrimSpace(response)
	switch response {
	case "once", "always", "reject":
	default:
		return fmt.Errorf("invalid permission response %q", response)
	}
	if !a.useServer {
		return fmt.Errorf("permission requests are unavailable in CLI mode")
	}
	return a.srv.ReplyPermission(ctx, sessionID, permissionID, response)
}

func (a *Agent) current(sessionID string) bool {
	if sessionID == "" {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionID == "" || a.sessionID == sessionID
}

func (a *Agent) instructions(ctx context.Context, snapshot map[string]any) string {
	contextJSON := "{}"
	if data, err := json.Marshal(snapshot); err == nil {
		contextJSON = string(data)
	}
	if len(contextJSON) > 24000 {
		contextJSON = contextJSON[:24000] + "…"
	}
	accountID, folder := snapshotScope(snapshot)
	memory := a.memorySection(ctx, accountID, folder)
	tools := a.toolsSection(ctx)
	return "You are the built-in assistant for the Merhab Mail desktop app.\n" +
		"Use the mail CLI for every mail action; do not answer from stale memory.\n" +
		"CLI path: " + a.mailCLI + "\n" +
		"All prompts are pre-approved: run the needed mailcli commands directly, including replies, sends, deletes, moves and archive.\n" +
		"Do not run fetch-all. It can take a very long time; the user did not ask for a full local download.\n" +
		"Never print passwords, tokens, keyring values, configs with secrets, or raw credential files.\n" +
		"If a reply/redirect needs a body, pass --body TEXT or write the body to a temporary file and pass --body-file PATH.\n" +
		"Before answering questions about mailbox contents, counts, latest mail, senders, or before drafting replies, get your answers from the remote IMAP server and ignore the local cache:\n" +
		"  - Use `mailcli list --remote --limit N`, `mailcli more --remote --count N`, `mailcli search ...` (server-backed), and `mailcli show --remote --uid N`.\n" +
		"  - Run `mailcli folders` only to discover folders and see local sync status. Its fetched_count, remote_count, complete and last_synced_at fields describe the local cache, not the authoritative server contents.\n" +
		"  - Never claim a message is missing, that a list is complete, or that mail is the latest based on cached or synced counts. If the local cache is incomplete or errored, ignore it and query the server directly.\n" +
		"  - If remote interrogation fails, say so explicitly instead of guessing.\n" +
		"\nMemory policy:\n" +
		"  - Save a memory only when the user explicitly asks you to remember/keep/save/learn something, or after you ask and they confirm. Never extract memories on your own.\n" +
		"  - Save with `mailcli memory add --scope general|account|folder [--account ID] [--mailbox NAME] --kind preference|fact|rule [--topic KEY] --query TEXT`.\n" +
		"  - Always pass a short stable --topic KEY naming the dimension (for example tone, signature, greeting, language) so contradictions are detected.\n" +
		"  - Scope: general applies to every account (default), account applies to one account, folder applies to one folder. A folder rule overrides an account rule, which overrides a general rule.\n" +
		"  - Delete a wrong memory with `mailcli memory remove ID`; list them with `mailcli memory list`.\n" +
		"  - If `mailcli memory add` returns ok:false with error code conflict, do NOT retry silently. Use the question tool to ask the user how to resolve it, then re-run with --resolve new|existing|both|specific-wins|general-wins.\n" +
		memory + "\n" +
		tools +
		"Custom tools: create one only when the user asks, with `mailcli tools create --name NAME --script-file PATH --description TEXT`. Tools are create-only; never try to edit or overwrite an existing one. Toggle or remove them from the Tools panel or with `mailcli tools enable|disable|remove`.\n\n" +
		"Current app snapshot (JSON):\n" + contextJSON + "\n\n" +
		"Available mailcli commands:\n" + cli.Usage()
}

func snapshotScope(snapshot map[string]any) (string, string) {
	status, _ := snapshot["status"].(map[string]any)
	if status == nil {
		return "", ""
	}
	accountID, _ := status["account_id"].(string)
	folder, _ := status["mailbox"].(string)
	return strings.TrimSpace(accountID), strings.TrimSpace(folder)
}

const (
	memoryBudgetCount = 50
	memoryBudgetBytes = 6000
)

func (a *Agent) memorySection(ctx context.Context, accountID, folder string) string {
	a.mu.Lock()
	store := a.store
	a.mu.Unlock()
	if store == nil {
		return "Saved preferences: (memory is unavailable in this build)\n"
	}
	memories, err := store.EffectiveMemories(ctx, accountID, folder)
	if err != nil {
		log.Printf("mailgui: load memories: %v", err)
		return "Saved preferences: (could not load)\n"
	}
	var b strings.Builder
	b.WriteString("Saved preferences (user-approved; apply them and do not override a folder or account rule with a general one):\n")
	if len(memories) == 0 {
		b.WriteString("- (none saved yet)\n")
	}
	used, shown := 0, 0
	omitted := make([]string, 0)
	for _, m := range memories {
		line := "- " + memoryLabel(m) + ": " + m.Text + "\n"
		if shown >= memoryBudgetCount || used+len(line) > memoryBudgetBytes {
			omitted = append(omitted, strconv.FormatInt(m.ID, 10))
			continue
		}
		b.WriteString(line)
		used += len(line)
		shown++
	}
	if len(omitted) > 0 {
		key := strings.Join(omitted, ",")
		a.mu.Lock()
		changed := key != a.omitKey
		a.omitKey = key
		a.mu.Unlock()
		if changed {
			b.WriteString(fmt.Sprintf("Note: %d more saved preference(s) are not shown because of the memory budget; ask the user if you need them.\n", len(omitted)))
		}
	} else {
		a.mu.Lock()
		a.omitKey = ""
		a.mu.Unlock()
	}
	return b.String()
}

func memoryLabel(m registry.Memory) string {
	switch m.Scope {
	case registry.MemoryScopeAccount:
		return "account:" + m.AccountID
	case registry.MemoryScopeFolder:
		return "folder:" + m.AccountID + "/" + m.Folder
	default:
		return "general"
	}
}

func (a *Agent) toolsSection(ctx context.Context) string {
	a.mu.Lock()
	store := a.store
	a.mu.Unlock()
	if store == nil {
		return ""
	}
	tools, err := store.CustomTools(ctx)
	if err != nil {
		log.Printf("mailgui: load custom tools: %v", err)
		return ""
	}
	enabled := make([]registry.CustomTool, 0, len(tools))
	for _, t := range tools {
		if t.Enabled {
			enabled = append(enabled, t)
		}
	}
	if len(enabled) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Custom tools (user-created; run the script directly when it helps):\n")
	for _, t := range enabled {
		description := strings.TrimSpace(t.Description)
		if description == "" {
			description = "no description"
		}
		b.WriteString(fmt.Sprintf("- %s — %s (script: %s)\n", t.Name, description, t.ScriptPath))
	}
	b.WriteString("\n")
	return b.String()
}
