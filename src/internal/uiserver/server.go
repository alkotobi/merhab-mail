package uiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"

	"merhabmail/internal/debug"
)

type ControlHandler func(context.Context, map[string]any) error

type Server struct {
	listener net.Listener
	server   *http.Server
	port     int

	mu        sync.RWMutex
	token     string
	onControl ControlHandler
}

func New(assets fs.FS) (*Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback: %w", err)
	}
	mux := http.NewServeMux()
	s := &Server{
		listener: listener,
		server:   &http.Server{Handler: mux},
		port:     listener.Addr().(*net.TCPAddr).Port,
	}
	mux.Handle("/", secure(http.FileServer(http.FS(assets))))
	mux.HandleFunc("/_mail/control", s.control)
	debug.Info("ui", "server listening addr=127.0.0.1:%d", s.port)
	go func() {
		if err := s.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			debug.Error("ui", "server error: %v", err)
		}
	}()
	return s, nil
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		debug.Warn("ui", "control rejected method=%s", r.Method)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	token := s.token
	handler := s.onControl
	s.mu.RUnlock()
	if token == "" || handler == nil {
		debug.Warn("ui", "control rejected not_ready")
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		debug.Warn("ui", "control rejected unauthorized")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		debug.Warn("ui", "control bad body err=%v", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		debug.Warn("ui", "control bad json err=%v", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	action, _ := payload["action"].(string)
	debug.Info("ui", "control request action=%s", action)
	if err := handler(r.Context(), payload); err != nil {
		debug.Error("ui", "control handler failed action=%s err=%v", action, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	debug.Info("ui", "control ok action=%s", action)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *Server) SetControl(token string, handler ControlHandler) {
	s.mu.Lock()
	s.token = token
	s.onControl = handler
	s.mu.Unlock()
	debug.Info("ui", "control handler registered")
}

func (s *Server) Port() int {
	return s.port
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src data:; font-src 'none'; connect-src 'self'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) URL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return fmt.Sprintf("http://127.0.0.1:%d%s", s.port, path)
}

func (s *Server) Close() error {
	if err := s.server.Close(); err != nil {
		return err
	}
	return nil
}
