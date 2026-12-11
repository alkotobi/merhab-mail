package google

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"merhabmail/internal/secret"
)

type Manager struct {
	cfg     Config
	account string

	mu    sync.Mutex
	token Token
}

func NewManager(accountID string, cfg Config) *Manager {
	return &Manager{cfg: cfg, account: strings.TrimSpace(accountID)}
}

func (m *Manager) AccessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.token.Valid() {
		return m.token.AccessToken, nil
	}
	refresh, err := secret.RefreshToken(m.account)
	if err != nil {
		return "", err
	}
	tok, err := Refresh(ctx, m.cfg, refresh)
	if err != nil {
		return "", fmt.Errorf("refresh google oauth token: %w", err)
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = refresh
	}
	m.token = tok
	return tok.AccessToken, nil
}

func (m *Manager) Invalidate() {
	m.mu.Lock()
	m.token = Token{}
	m.mu.Unlock()
}

func (m *Manager) ForceRefresh(ctx context.Context) (string, error) {
	m.mu.Lock()
	m.token = Token{}
	m.mu.Unlock()
	return m.AccessToken(ctx)
}

// Expiry exposes expiry for tests/debugging; zero means unknown.
func (m *Manager) Expiry() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.token.Expiry
}
