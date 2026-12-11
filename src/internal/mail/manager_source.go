package mail

import (
	"context"
	"errors"
	"fmt"
	"time"

	"merhabmail/internal/imapclient"
	"merhabmail/internal/registry"
)

func (m *Manager) acquireSource(ctx context.Context, account registry.Account, mailbox string) (imapclient.Source, error) {
	m.mu.RLock()
	existing := m.sources[account.ID]
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return nil, fmt.Errorf("manager is closed")
	}
	if existing != nil {
		if existing.Alive() {
			err := existing.SelectMailbox(ctx, mailbox)
			if err == nil {
				m.clearConnectionLimit(account.ID)
				return existing, nil
			}
			if isConnectionLimit(err) || errors.Is(err, imapclient.ErrAuth) || isRetryable(err) {
				_ = existing.Close()
				m.mu.Lock()
				if m.sources[account.ID] == existing {
					delete(m.sources, account.ID)
				}
				m.mu.Unlock()
			}
			return nil, err
		}
		_ = existing.Close()
		m.mu.Lock()
		if m.sources[account.ID] == existing {
			delete(m.sources, account.ID)
		}
		m.mu.Unlock()
	}
	if remaining := m.connectionLimitRemaining(account.ID); remaining > 0 {
		return nil, fmt.Errorf("%w: account %s retry in %s", errConnectionCooldown, account.ID, remaining.Round(time.Second))
	}
	source, err := m.factory(ctx, account, mailbox)
	if err != nil {
		return nil, fmt.Errorf("open folder %s/%s: %w", account.ID, mailbox, err)
	}
	if err := source.SelectMailbox(ctx, mailbox); err != nil {
		_ = source.Close()
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = source.Close()
		return nil, fmt.Errorf("manager is closed")
	}
	if current := m.sources[account.ID]; current != nil && current.Alive() {
		m.mu.Unlock()
		_ = source.Close()
		if err := current.SelectMailbox(ctx, mailbox); err != nil {
			return nil, err
		}
		m.clearConnectionLimit(account.ID)
		return current, nil
	}
	m.sources[account.ID] = source
	m.mu.Unlock()
	m.clearConnectionLimit(account.ID)
	return source, nil
}

func (m *Manager) ensureSource(ctx context.Context, rt *runtime) error {
	if m == nil || rt == nil {
		return fmt.Errorf("folder is unavailable")
	}
	if m.factory == nil {
		return fmt.Errorf("source factory is nil")
	}
	rt.mu.Lock()
	errMsg := rt.err
	rt.mu.Unlock()
	if errMsg != "" {
		return fmt.Errorf("folder %s/%s: %s", rt.key.AccountID, rt.key.Mailbox, errMsg)
	}
	source, err := m.acquireSource(ctx, rt.account, rt.key.Mailbox)
	if err != nil {
		return err
	}
	m.mu.RLock()
	st := m.stores[rt.account.ID]
	m.mu.RUnlock()
	rt.mu.Lock()
	rt.source = source
	if rt.service == nil && st != nil {
		limit := m.limit
		if limit < 1 {
			limit = rt.account.Limit
		}
		if limit < 1 {
			limit = 100
		}
		preview := m.previewBytes
		if preview <= 0 {
			preview = rt.account.PreviewBytes
		}
		if preview < 0 {
			preview = 0
		}
		rt.service = New(source, st, m.blacklist, limit, preview)
		rt.service.SetIdentity(rt.key.Mailbox, rt.folder.UIDValidity)
	} else if rt.service != nil {
		rt.service.SetSource(source)
	}
	service := rt.service
	rt.mu.Unlock()
	if service == nil {
		return fmt.Errorf("folder %s/%s account store is unavailable", rt.key.AccountID, rt.key.Mailbox)
	}
	return nil
}
