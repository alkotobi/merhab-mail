package mail

import (
	"context"
	"fmt"

	"merhabmail/internal/registry"
)

func (m *Manager) FetchAll(ctx context.Context, key FolderKey) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	resolved := rt.key
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		err = fmt.Errorf("open folder %s/%s: %w", resolved.AccountID, resolved.Mailbox, err)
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
	err = rt.service.FetchAll(m.effective(ctx), progress)
	if err != nil {
		m.notify("mail.error", map[string]any{
			"account_id": resolved.AccountID,
			"mailbox":    resolved.Mailbox,
			"message":    err.Error(),
		})
	} else if m.reg != nil {
		rt.mu.Lock()
		rt.lastError = ""
		rt.folder.LastError = ""
		state := registry.FolderSyncState{
			UIDValidity:  rt.folder.UIDValidity,
			UIDCount:     rt.folder.UIDCount,
			LastSyncedAt: rt.lastSyncedAt,
		}
		rt.mu.Unlock()
		_ = m.reg.SetFolderSyncState(m.effective(ctx), resolved.AccountID, resolved.Mailbox, state)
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
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return "", err
	}
	attachment, err := rt.service.attachmentBytes(m.effective(ctx), uid, id)
	if err != nil {
		return "", err
	}
	return SaveAttachment(attachment)
}
