package mail

import "context"

func (m *Manager) RemoteList(ctx context.Context, key FolderKey) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	lock := m.accountLock(rt.key.AccountID)
	lock.Lock()
	defer lock.Unlock()
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return nil, m.failRuntime(rt, err)
	}
	return rt.service.RemoteList(m.effective(ctx))
}

func (m *Manager) RemoteMore(ctx context.Context, key FolderKey, count int) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	lock := m.accountLock(rt.key.AccountID)
	lock.Lock()
	defer lock.Unlock()
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return nil, m.failRuntime(rt, err)
	}
	return rt.service.RemoteMore(m.effective(ctx), count)
}

func (m *Manager) RemoteShow(ctx context.Context, key FolderKey, uid uint32) (Detail, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return Detail{}, err
	}
	lock := m.accountLock(rt.key.AccountID)
	lock.Lock()
	defer lock.Unlock()
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return Detail{}, m.failRuntime(rt, err)
	}
	return rt.service.RemoteShow(m.effective(ctx), uid)
}
