package mail

import (
	"context"
	"fmt"
	"time"
)

func (m *Manager) FetchAll(ctx context.Context, key FolderKey) error {
	return m.fetchAll(ctx, key)
}

// FetchAllInteractive downloads a full folder at the top of the sync queue,
// preempting whatever sync is currently running.
func (m *Manager) FetchAllInteractive(ctx context.Context, key FolderKey) error {
	if m == nil || m.sched == nil {
		return m.FetchAll(ctx, key)
	}
	resolved, err := m.Resolve(key)
	if err != nil {
		return err
	}
	return m.sched.submitInteractiveOp(ctx, resolved, "fetch_all", func(opCtx context.Context) error {
		return m.fetchAll(opCtx, resolved)
	})
}

func (m *Manager) fetchAll(ctx context.Context, key FolderKey) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	resolved := rt.key
	lock := m.accountLock(resolved.AccountID)
	lock.Lock()
	defer lock.Unlock()
	ctx = m.effective(ctx)
	if err := m.ensureSource(ctx, rt); err != nil {
		if ctx.Err() != nil {
			return m.preemptRuntime(rt)
		}
		err = fmt.Errorf("open folder %s/%s: %w", resolved.AccountID, resolved.Mailbox, err)
		m.handleSyncFailure(rt, err)
		m.notify("mail.error", map[string]any{
			"account_id": resolved.AccountID,
			"mailbox":    resolved.Mailbox,
			"message":    err.Error(),
		})
		return err
	}
	progress := func(done, total int, phase string) {
		m.notify("mail.fetch_all_progress", map[string]any{
			"account_id": resolved.AccountID,
			"mailbox":    resolved.Mailbox,
			"done":       done,
			"total":      total,
			"phase":      phase,
			"complete":   phase == "complete",
		})
	}
	err = rt.service.FetchAll(ctx, progress)
	if err != nil && ctx.Err() != nil {
		return m.preemptRuntime(rt)
	}
	if err != nil {
		m.handleSyncFailure(rt, err)
		m.notify("mail.error", map[string]any{
			"account_id": resolved.AccountID,
			"mailbox":    resolved.Mailbox,
			"message":    err.Error(),
		})
	} else if m.reg != nil {
		state := m.refreshState(m.effective(ctx), rt, time.Now().Unix())
		state.FetchedCount = rt.service.Stats().Fetched
		state.LastError = ""
		_ = m.reg.SetFolderSyncState(m.effective(ctx), resolved.AccountID, resolved.Mailbox, state)
		rt.mu.Lock()
		rt.lastError = ""
		rt.lastSyncedAt = state.LastSyncedAt
		rt.folder.LastError = ""
		rt.folder.UIDValidity = state.UIDValidity
		rt.folder.UIDCount = state.UIDCount
		rt.folder.FetchedCount = state.FetchedCount
		rt.folder.LastSyncedAt = state.LastSyncedAt
		rt.mu.Unlock()
		m.emitFolderStatus(rt)
	}
	m.notifyMailChanged(resolved)
	return err
}

func (m *Manager) MoreCached(ctx context.Context, key FolderKey, count int) ([]Message, Stats, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, Stats{}, err
	}
	return rt.service.MoreCached(m.effective(ctx), count)
}

func (m *Manager) DownloadAttachment(ctx context.Context, key FolderKey, uid uint32, id string) (string, error) {
	if _, err := m.List(ctx, key); err != nil {
		return "", err
	}
	rt, err := m.runtimeFor(key)
	if err != nil {
		return "", err
	}
	lock := m.accountLock(rt.key.AccountID)
	lock.Lock()
	defer lock.Unlock()
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return "", err
	}
	attachment, err := rt.service.attachmentBytes(m.effective(ctx), uid, id)
	if err != nil {
		return "", err
	}
	return SaveAttachment(attachment)
}
