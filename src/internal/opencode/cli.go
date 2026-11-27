package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

// CLI drives the opencode command-line tool. Each prompt is a single
// `opencode run --format json` invocation whose JSON stdout is streamed to the
// UI; metadata (sessions, models, agents) comes from the matching subcommands.
// No long-lived server is used or supervised.
type CLI struct {
	Bin string

	mu  sync.RWMutex
	dir string
}

// NewCLI returns a CLI bound to the given binary (default "opencode") and
// working directory (empty = inherit the process working directory).
func NewCLI(bin, dir string) *CLI {
	if strings.TrimSpace(bin) == "" {
		bin = "opencode"
	}
	return &CLI{Bin: bin, dir: dir}
}

// SetDir changes the working directory used by subsequent invocations. It is
// safe to call while other commands are running.
func (c *CLI) SetDir(dir string) {
	c.mu.Lock()
	c.dir = dir
	c.mu.Unlock()
}

// Dir returns the current working directory (empty = inherit the process cwd).
func (c *CLI) Dir() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.dir
}

// RunEvent is one JSON object emitted by `opencode run --format json`.
type RunEvent struct {
	Type      string          `json:"type"`
	Timestamp int64           `json:"timestamp"`
	SessionID string          `json:"sessionID"`
	Part      json.RawMessage `json:"part"`
}

// RunOptions configures a single prompt invocation.
type RunOptions struct {
	SessionID string
	Message   string
	Model     string
	Agent     string
	Title     string
	Files     []string
	Auto      bool
	// Command, when set, runs a slash command instead of a plain prompt; the
	// message becomes the command's arguments.
	Command string
}

// RunError reports a failed `opencode run`.
type RunError struct{ Message string }

func (e *RunError) Error() string { return e.Message }

func (c *CLI) runArgs(o RunOptions) []string {
	args := []string{"run", "--format", "json"}
	if o.Auto {
		args = append(args, "--auto")
	}
	if o.SessionID != "" {
		args = append(args, "--session", o.SessionID)
	}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	if o.Agent != "" {
		args = append(args, "--agent", o.Agent)
	}
	if o.Command != "" {
		args = append(args, "--command", o.Command)
	}
	if o.Title != "" {
		args = append(args, "--title", o.Title)
	}
	for _, f := range o.Files {
		args = append(args, "--file", f)
	}
	if o.Message != "" {
		args = append(args, "--", o.Message)
	}
	return args
}

// Run executes a prompt and streams each JSON event to onEvent. It returns
// after the process exits; a non-zero exit becomes a *RunError.
func (c *CLI) Run(ctx context.Context, o RunOptions, onEvent func(RunEvent)) error {
	cmd := exec.CommandContext(ctx, c.Bin, c.runArgs(o)...)
	if d := c.Dir(); d != "" {
		cmd.Dir = d
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("opencode: stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("opencode: start: %w", err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var ev RunEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Type == "" {
			continue
		}
		if onEvent != nil {
			onEvent(ev)
		}
	}

	waitErr := cmd.Wait()
	if waitErr != nil && ctx.Err() == nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return &RunError{Message: msg}
	}
	return nil
}

// exec runs a subcommand and returns stdout.
func (c *CLI) exec(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	if d := c.Dir(); d != "" {
		cmd.Dir = d
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("opencode %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// execFile runs a subcommand capturing stdout to a temporary file, then reads
// it back. Some subcommands (notably `export`) truncate their output when
// stdout is a pipe, so a regular file is used instead.
func (c *CLI) execFile(ctx context.Context, args ...string) ([]byte, error) {
	f, err := os.CreateTemp("", "brainchat-out-*.json")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	defer os.Remove(name)
	defer f.Close()

	cmd := exec.CommandContext(ctx, c.Bin, args...)
	if d := c.Dir(); d != "" {
		cmd.Dir = d
	}
	cmd.Stdout = f
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("opencode %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return os.ReadFile(name)
}

// Version returns the CLI version string.
func (c *CLI) Version(ctx context.Context) (string, error) {
	out, err := c.exec(ctx, "--version")
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return line, nil
}

type sessionRow struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Updated   int64  `json:"updated"`
	Created   int64  `json:"created"`
	Directory string `json:"directory"`
	ProjectID string `json:"projectId"`
}

// Sessions lists known sessions newest-first.
func (c *CLI) Sessions(ctx context.Context) ([]Session, error) {
	out, err := c.exec(ctx, "session", "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var rows []sessionRow
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &rows); err != nil {
			return nil, fmt.Errorf("opencode: decode sessions: %w", err)
		}
	}
	sessions := make([]Session, 0, len(rows))
	for _, r := range rows {
		sessions = append(sessions, Session{
			ID:        r.ID,
			Title:     r.Title,
			Directory: r.Directory,
			ProjectID: r.ProjectID,
			Time:      TimeStamp{Created: r.Created, Updated: r.Updated},
		})
	}
	return sessions, nil
}

// DeleteSession removes a session.
func (c *CLI) DeleteSession(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	_, err := c.exec(ctx, "session", "delete", id)
	return err
}

type exportFile struct {
	Messages []struct {
		Info  json.RawMessage   `json:"info"`
		Parts []json.RawMessage `json:"parts"`
	} `json:"messages"`
}

// SessionMessages returns the stored transcript for a session.
//
// `opencode export` can produce megabytes of JSON and drops buffered output
// when stdout is a pipe (the process exits before the write drains). We capture
// it through a real file so the child sees a seekable sink and flushes fully.
func (c *CLI) SessionMessages(ctx context.Context, id string) ([]MessageEntry, error) {
	out, err := c.execFile(ctx, "export", id)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return []MessageEntry{}, nil
	}
	var export exportFile
	if err := json.Unmarshal(out, &export); err != nil {
		return nil, fmt.Errorf("opencode: decode export: %w", err)
	}
	entries := make([]MessageEntry, 0, len(export.Messages))
	for _, m := range export.Messages {
		entries = append(entries, MessageEntry{Info: m.Info, Parts: m.Parts})
	}
	return entries, nil
}

// Models lists available models as "provider/model" identifiers.
func (c *CLI) Models(ctx context.Context) ([]ModelInfo, error) {
	out, err := c.exec(ctx, "models")
	if err != nil {
		return nil, err
	}
	models := make([]ModelInfo, 0, 64)
	for _, ln := range strings.Split(string(out), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		ref, err := ParseModelRef(ln)
		if err != nil {
			continue
		}
		models = append(models, ModelInfo{
			ID:         ref.ModelID,
			ProviderID: ref.ProviderID,
			Provider:   ref.ProviderID,
			Name:       ref.ModelID,
		})
	}
	return models, nil
}

var agentLine = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*\(([A-Za-z0-9_.-]+)\)$`)

// Agents lists configured agents.
func (c *CLI) Agents(ctx context.Context) ([]AgentInfo, error) {
	out, err := c.exec(ctx, "agent", "list")
	if err != nil {
		return nil, err
	}
	agents := make([]AgentInfo, 0, 8)
	for _, ln := range strings.Split(string(out), "\n") {
		m := agentLine.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		agents = append(agents, AgentInfo{Name: m[1], Mode: m[2]})
	}
	return agents, nil
}
