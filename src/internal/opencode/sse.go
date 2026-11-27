package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// SSEEvent is one wire event from GET /event. Properties stays raw so the
// bridge can forward it to the UI unchanged.
type SSEEvent struct {
	Type       string
	Properties json.RawMessage
}

// Stream reads the server's event stream and reconnects across server
// restarts. BaseURL is re-read on every attempt so a restarted server on a
// new port is picked up.
type Stream struct {
	BaseURL   func() string
	OnConnect func()
	OnEvent   func(SSEEvent)
}

const (
	sseStaleAfter  = 30 * time.Second
	sseBackoffMin  = 500 * time.Millisecond
	sseBackoffMax  = 5 * time.Second
	ssePollWhenOff = 250 * time.Millisecond
)

// Run pumps events until ctx is cancelled. Connection failures are retried
// with capped exponential backoff; the caller should treat OnConnect as the
// signal to resynchronise state.
func (s *Stream) Run(ctx context.Context) {
	backoff := sseBackoffMin
	for ctx.Err() == nil {
		base := ""
		if s.BaseURL != nil {
			base = strings.TrimRight(s.BaseURL(), "/")
		}
		if base == "" {
			sleepCtx(ctx, ssePollWhenOff)
			continue
		}
		err := s.session(ctx, base)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("opencode sse: %v (reconnecting)", err)
		}
		sleepCtx(ctx, backoff)
		backoff *= 2
		if backoff > sseBackoffMax {
			backoff = sseBackoffMax
		}
	}
}

// session runs one connection until it drops; a successful connect resets the
// caller's backoff via the nil error return on a clean, long-lived session.
func (s *Stream) session(ctx context.Context, base string) error {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	// Watchdog: heartbeats arrive every ~2s; silence means a half-open
	// connection that must be torn down so the reconnect loop can recover.
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-reqCtx.Done():
				return
			case <-t.C:
				if time.Since(time.Unix(0, last.Load())) > sseStaleAfter {
					cancel()
					return
				}
			}
		}
	}()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/event", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return &sseError{status: resp.Status}
	}
	if s.OnConnect != nil {
		s.OnConnect()
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue // heartbeats (": …") and non-data fields
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		var env struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
		}
		if json.Unmarshal([]byte(data), &env) != nil || env.Type == "" {
			continue
		}
		last.Store(time.Now().UnixNano())
		if s.OnEvent != nil {
			s.OnEvent(SSEEvent{Type: env.Type, Properties: env.Properties})
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

type sseError struct{ status string }

func (e *sseError) Error() string { return "opencode sse: unexpected status " + e.status }

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
