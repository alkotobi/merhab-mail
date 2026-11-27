package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server supervises one `opencode serve` process and talks to its HTTP API.
// Prompts go through prompt_async so interactive questions and permission
// requests surface on the /event stream and can be answered live.
type Server struct {
	bin string
	dir string

	opMu sync.Mutex // serializes start/stop/restart

	mu      sync.Mutex
	port    int
	cmd     *exec.Cmd
	baseURL string
	healthy bool
	done    chan struct{} // closed when the current cmd has exited

	client *http.Client
}

// NewServer returns a server bound to the given binary and project directory.
// The process is not started until Start is called.
func NewServer(bin, dir string) *Server {
	if strings.TrimSpace(bin) == "" {
		bin = "opencode"
	}
	return &Server{
		bin:    bin,
		dir:    dir,
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

// Start spawns `opencode serve` (if not already running) and waits until it
// reports healthy. A 60s bound applies to the whole operation.
func (s *Server) Start(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.startLocked(ctx)
}

// SetDir restarts the server in a different project directory. It is a no-op
// when the directory is unchanged.
func (s *Server) SetDir(ctx context.Context, dir string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if dir == s.dir && s.cmd != nil {
		return nil
	}
	s.stopLocked()
	s.dir = dir
	return s.startLocked(ctx)
}

// Close kills the server process.
func (s *Server) Close() {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.stopLocked()
}

// Dir returns the project directory the server runs in.
func (s *Server) Dir() string {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.dir
}

// BaseURL returns the server's base URL, or "" while it is not running.
func (s *Server) BaseURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.baseURL
}

// Healthy reports whether the last health probe succeeded.
func (s *Server) Healthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.healthy
}

// WaitHealthy blocks until the server reports healthy or ctx expires.
func (s *Server) WaitHealthy(ctx context.Context) error {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		if s.Healthy() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("opencode serve: %w", ctx.Err())
		case <-t.C:
		}
	}
}

func (s *Server) startLocked(ctx context.Context) error {
	if s.healthy {
		return nil
	}
	if s.port == 0 {
		p, err := freePort()
		if err != nil {
			return fmt.Errorf("opencode serve: pick port: %w", err)
		}
		s.port = p
	}
	cmd := exec.Command(s.bin, "serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(s.port))
	cmd.Dir = s.dir
	setupProc(cmd)
	var logBuf bytes.Buffer
	cmd.Stdout = &logWriter{prefix: "opencode-serve: "}
	cmd.Stderr = &logWriter{prefix: "opencode-serve: ", capture: &logBuf}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("opencode serve: start: %w", err)
	}
	done := make(chan struct{})
	s.mu.Lock()
	s.cmd = cmd
	s.baseURL = "http://127.0.0.1:" + strconv.Itoa(s.port)
	s.healthy = false
	s.done = done
	s.mu.Unlock()

	go func() {
		err := cmd.Wait()
		close(done)
		s.mu.Lock()
		if s.cmd == cmd {
			s.healthy = false
		}
		s.mu.Unlock()
		if err != nil {
			log.Printf("opencode serve: exited: %v", err)
		}
	}()

	waitCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.waitHealthyLocked(waitCtx, cmd, &logBuf); err != nil {
		s.stopLocked()
		return err
	}
	log.Printf("opencode serve: ready on %s (dir %s)", s.BaseURL(), s.dir)
	return nil
}

func (s *Server) waitHealthyLocked(ctx context.Context, cmd *exec.Cmd, logBuf *bytes.Buffer) error {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		base := s.baseURL
		same := s.cmd == cmd
		s.mu.Unlock()
		if !same {
			return fmt.Errorf("opencode serve: replaced while starting")
		}
		if base != "" {
			pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
			ok, err := probeHealthy(pctx, base)
			pcancel()
			if err == nil && ok {
				s.mu.Lock()
				if s.cmd != cmd {
					s.mu.Unlock()
					return fmt.Errorf("opencode serve: replaced while starting")
				}
				s.healthy = true
				s.mu.Unlock()
				return nil
			}
		}
		select {
		case <-ctx.Done():
			msg := strings.TrimSpace(logBuf.String())
			if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
				msg = msg[i+1:]
			}
			if msg == "" {
				msg = ctx.Err().Error()
			}
			return fmt.Errorf("opencode serve: not healthy in time: %s", msg)
		case <-t.C:
		}
	}
}

func probeHealthy(ctx context.Context, base string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/global/health", nil)
	if err != nil {
		return false, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var h struct {
		Healthy bool `json:"healthy"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&h); err != nil {
		return false, err
	}
	return h.Healthy, nil
}

func (s *Server) stopLocked() {
	s.mu.Lock()
	cmd := s.cmd
	done := s.done
	s.cmd = nil
	s.done = nil
	s.healthy = false
	s.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = signalProc(cmd, termSignal())
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = signalProc(cmd, killSignal())
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				log.Printf("opencode serve: process did not exit")
			}
		}
	}
}

// apiRequest performs one HTTP call against the server. A non-2xx response
// becomes an error carrying the response body (capped).
func (s *Server) apiRequest(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	base := s.BaseURL()
	if base == "" {
		return fmt.Errorf("opencode serve: not running")
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	u := base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("opencode serve: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("opencode serve: %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return fmt.Errorf("opencode serve: %s %s: %s: %s", method, path, resp.Status, msg)
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("opencode serve: %s %s: decode: %w", method, path, err)
		}
	}
	return nil
}

func (s *Server) dirQuery() url.Values {
	d := s.Dir()
	if d == "" {
		return nil
	}
	return url.Values{"directory": []string{d}}
}

// CreateSession creates a session in the current project and returns its
// stored info (id, title, time, directory).
func (s *Server) CreateSession(ctx context.Context, title string) (Session, error) {
	body := map[string]any{}
	if title != "" {
		body["title"] = title
	}
	var sess Session
	err := s.apiRequest(ctx, http.MethodPost, "/session", s.dirQuery(), body, &sess)
	if err != nil {
		return Session{}, err
	}
	if sess.ID == "" {
		return Session{}, fmt.Errorf("opencode serve: create session: empty id")
	}
	return sess, nil
}

// Prompt queues a prompt on an existing session. Processing is asynchronous;
// progress arrives on the event stream.
func (s *Server) Prompt(ctx context.Context, sessionID string, parts []Part, system, model, agent string) error {
	body := map[string]any{"parts": parts}
	if system != "" {
		body["system"] = system
	}
	if model != "" {
		if ref, err := ParseModelRef(model); err == nil && ref != nil {
			body["model"] = map[string]string{"providerID": ref.ProviderID, "modelID": ref.ModelID}
		}
	}
	if agent != "" {
		body["agent"] = agent
	}
	return s.apiRequest(ctx, http.MethodPost, "/session/"+url.PathEscape(sessionID)+"/prompt_async", s.dirQuery(), body, nil)
}

// Abort stops the active turn on a session.
func (s *Server) Abort(ctx context.Context, sessionID string) error {
	return s.apiRequest(ctx, http.MethodPost, "/session/"+url.PathEscape(sessionID)+"/abort", s.dirQuery(), nil, nil)
}

// PendingQuestions lists questions still waiting for an answer.
func (s *Server) PendingQuestions(ctx context.Context) ([]QuestionAsk, error) {
	var out []QuestionAsk
	err := s.apiRequest(ctx, http.MethodGet, "/question", s.dirQuery(), nil, &out)
	return out, err
}

// PendingPermissions lists permission requests still waiting for a decision.
func (s *Server) PendingPermissions(ctx context.Context) ([]PermissionAsk, error) {
	var out []PermissionAsk
	err := s.apiRequest(ctx, http.MethodGet, "/permission", s.dirQuery(), nil, &out)
	return out, err
}

// ReplyQuestion answers one question request. answers holds the selected
// option labels, one inner slice per question in the request.
func (s *Server) ReplyQuestion(ctx context.Context, requestID string, answers [][]string) error {
	if answers == nil {
		answers = [][]string{}
	}
	body := map[string]any{"answers": answers}
	return s.apiRequest(ctx, http.MethodPost, "/question/"+url.PathEscape(requestID)+"/reply", s.dirQuery(), body, nil)
}

// RejectQuestion dismisses a question request.
func (s *Server) RejectQuestion(ctx context.Context, requestID string) error {
	return s.apiRequest(ctx, http.MethodPost, "/question/"+url.PathEscape(requestID)+"/reject", s.dirQuery(), nil, nil)
}

// ReplyPermission answers one permission request with "once", "always", or
// "reject".
func (s *Server) ReplyPermission(ctx context.Context, sessionID, permissionID, response string) error {
	body := map[string]any{"response": response}
	path := "/session/" + url.PathEscape(sessionID) + "/permissions/" + url.PathEscape(permissionID)
	return s.apiRequest(ctx, http.MethodPost, path, s.dirQuery(), body, nil)
}

// freePort asks the kernel for a free TCP port on the loopback interface.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// logWriter forwards the server's output to the process log, optionally
// keeping a small capture buffer for error reports.
type logWriter struct {
	prefix  string
	capture *bytes.Buffer
}

func (w *logWriter) Write(p []byte) (int, error) {
	for _, ln := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			log.Print(w.prefix + ln)
		}
	}
	if w.capture != nil {
		w.capture.Write(p)
		if w.capture.Len() > 8<<10 {
			w.capture.Reset()
		}
	}
	return len(p), nil
}
