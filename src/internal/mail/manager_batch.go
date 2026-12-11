package mail

import (
	"context"
	"fmt"
	"strings"
)

func (m *Manager) batchRuntime(ctx context.Context, key FolderKey) (*runtime, func(), error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, nil, err
	}
	lock := m.accountLock(rt.key.AccountID)
	lock.Lock()
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		lock.Unlock()
		return nil, nil, m.failRuntime(rt, err)
	}
	return rt, lock.Unlock, nil
}

func (m *Manager) validateMoveTarget(ctx context.Context, accountID, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", fmt.Errorf("target mailbox is empty")
	}
	if m.reg != nil {
		folder, err := m.reg.GetFolder(m.effective(ctx), accountID, target)
		if err != nil {
			return "", fmt.Errorf("target folder %q: %w", target, err)
		}
		if !folder.Selectable {
			return "", fmt.Errorf("target folder %q is not selectable", target)
		}
	}
	return target, nil
}

func (m *Manager) SetRead(ctx context.Context, key FolderKey, uids []uint32, read bool) error {
	rt, unlock, err := m.batchRuntime(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return rt.service.SetRead(m.effective(ctx), uids, read)
}

func (m *Manager) DeleteMany(ctx context.Context, key FolderKey, uids []uint32) error {
	rt, unlock, err := m.batchRuntime(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return rt.service.DeleteMany(m.effective(ctx), uids)
}

func (m *Manager) ArchiveMany(ctx context.Context, key FolderKey, uids []uint32) error {
	rt, unlock, err := m.batchRuntime(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return rt.service.ArchiveMany(m.effective(ctx), uids)
}

func (m *Manager) MoveMany(ctx context.Context, key FolderKey, uids []uint32, target string) error {
	target, err := m.validateMoveTarget(ctx, key.AccountID, target)
	if err != nil {
		return err
	}
	rt, unlock, err := m.batchRuntime(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return rt.service.MoveMany(m.effective(ctx), uids, target)
}
