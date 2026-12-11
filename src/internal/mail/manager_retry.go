package mail

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"

	"merhabmail/internal/debug"
	"merhabmail/internal/imapclient"
)

const (
	retryBase = 2 * time.Second
	retryMax  = 5 * time.Minute
)

var errConnectionCooldown = errors.New("imap cooldown active")

type connLimitState struct {
	failures int
	until    time.Time
}

func isConnectionLimit(err error) bool {
	return imapclient.IsConnectionLimit(err)
}

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isConnectionLimit(err) {
		return true
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		switch imapErr.Code {
		case imap.ResponseCodeTooMany, imap.ResponseCodeUnavailable, imap.ResponseCodeLimit,
			imap.ResponseCodeInUse, imap.ResponseCodeOverQuota, imap.ResponseCodeServerBug,
			imap.ResponseCodeCorruption:
			return true
		case imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed,
			imap.ResponseCodeExpired, imap.ResponseCodeNoPerm:
			return false
		}
		if imapErr.Type == imap.StatusResponseTypeBye {
			return true
		}
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{
		"connection reset", "broken pipe", "connection closed", "use of closed network connection",
		"server disconnected", "unexpected eof", "tls", "timeout",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func retryDelay(failures int) time.Duration {
	exponent := failures - 1
	if exponent < 0 {
		exponent = 0
	}
	if exponent > 8 {
		exponent = 8
	}
	delay := retryBase * time.Duration(1<<exponent)
	if delay > retryMax {
		delay = retryMax
	}
	return delay + time.Duration(rand.Int63n(int64(delay/4)+1))
}

func (m *Manager) connectionLimitRemaining(accountID string) time.Duration {
	m.mu.RLock()
	state := m.connLimits[accountID]
	if state == nil {
		m.mu.RUnlock()
		return 0
	}
	remaining := time.Until(state.until)
	m.mu.RUnlock()
	if remaining < 0 {
		return 0
	}
	return remaining
}

func (m *Manager) noteConnectionLimit(accountID string) time.Duration {
	now := time.Now()
	m.mu.Lock()
	state := m.connLimits[accountID]
	if state == nil {
		state = &connLimitState{}
		m.connLimits[accountID] = state
	}
	state.failures++
	failures := state.failures
	delay := retryDelay(failures)
	state.until = now.Add(delay)
	m.mu.Unlock()
	debug.Log("mail", "connection limit account=%s failures=%d retry_in=%s", accountID, failures, delay)
	return delay
}

func (m *Manager) clearConnectionLimit(accountID string) {
	m.mu.Lock()
	delete(m.connLimits, accountID)
	m.mu.Unlock()
}

func (m *Manager) handleSyncFailure(rt *runtime, err error) {
	if rt == nil || err == nil {
		return
	}
	if errors.Is(err, errConnectionCooldown) {
		delay := m.connectionLimitRemaining(rt.key.AccountID)
		if delay <= 0 {
			delay = retryBase
		}
		m.scheduleRetryAfter(rt, delay)
		return
	}
	if isConnectionLimit(err) {
		m.scheduleRetryAfter(rt, m.noteConnectionLimit(rt.key.AccountID))
		return
	}
	if isRetryable(err) {
		m.scheduleRetry(rt)
	}
}

func (m *Manager) scheduleRetry(rt *runtime) {
	if m == nil || rt == nil {
		return
	}
	rt.mu.Lock()
	rt.failures++
	delay := retryDelay(rt.failures)
	rt.retryAt = time.Now().Add(delay)
	rt.mu.Unlock()
	m.scheduleRetryAfter(rt, delay)
}

func (m *Manager) scheduleRetryAfter(rt *runtime, delay time.Duration) {
	if m == nil || rt == nil || delay <= 0 {
		return
	}
	debugRetry(rt.key, delay)
	key := rt.key
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			if m.sched != nil {
				_ = m.sched.submitBackground(key)
			}
		case <-m.ctx.Done():
		}
	}()
}

func (m *Manager) noteSyncSuccess(rt *runtime) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.failures = 0
	rt.retryAt = time.Time{}
	rt.mu.Unlock()
	m.clearConnectionLimit(rt.key.AccountID)
}

func debugRetry(key FolderKey, delay time.Duration) {
	debug.Log("mail", "sync retry account=%s mailbox=%s in=%s", key.AccountID, key.Mailbox, delay)
}
