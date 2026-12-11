package mail

import (
	"context"
	"path/filepath"

	"merhabmail/internal/registry"
)

// preemptRuntime clears transient sync flags for a folder whose sync was
// interrupted, without persisting an error or a sync timestamp.
func (m *Manager) preemptRuntime(rt *runtime) error {
	rt.mu.Lock()
	rt.syncing = false
	rt.loading = false
	rt.mu.Unlock()
	m.emitFolderStatus(rt)
	return ErrSyncPreempted
}

func (m *Manager) refreshState(ctx context.Context, rt *runtime, fallbackSyncedAt int64) registry.FolderSyncState {
	state := registry.FolderSyncState{
		UIDValidity:    rt.folder.UIDValidity,
		UIDCount:       rt.folder.UIDCount,
		UIDNext:        rt.folder.UIDNext,
		HighestModSeq:  rt.folder.HighestModSeq,
		FetchedCount:   rt.folder.FetchedCount,
		LastSyncedAt:   fallbackSyncedAt,
		LastFullSyncAt: rt.folder.LastFullSyncAt,
		LastError:      "",
	}
	if rt.service == nil {
		return state
	}
	validity, count, next, modseq, fullAt := rt.service.SyncState()
	if validity != 0 {
		state.UIDValidity = validity
	}
	state.UIDCount = count
	state.UIDNext = next
	state.HighestModSeq = modseq
	state.LastFullSyncAt = fullAt
	return state
}

func (m *Manager) notifyMailChanged(key FolderKey) {
	if key.AccountID == "" || key.Mailbox == "" {
		return
	}
	stats := Stats{}
	m.mu.RLock()
	rt := m.runtimes[key]
	m.mu.RUnlock()
	if rt != nil && rt.service != nil {
		stats = rt.service.Stats()
	}
	m.notify("mail.changed", map[string]any{
		"account_id": key.AccountID,
		"mailbox":    key.Mailbox,
		"count":      stats.Important,
		"stats":      stats,
	})
}

func configDirFromDB(path string) string {
	if path == "" {
		return ""
	}
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "accounts" {
		return filepath.Dir(dir)
	}
	return dir
}

func serviceReady(s *Service) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}
