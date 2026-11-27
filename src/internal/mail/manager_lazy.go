package mail

import (
	"context"
	"fmt"
	"strings"
	"time"

	"merhabmail/internal/app"
	"merhabmail/internal/registry"
	"merhabmail/internal/smtpclient"
	"merhabmail/internal/store"
)

const sendTimeout = 45 * time.Second

func (m *Manager) QuickLoad(ctx context.Context) error {
	if m == nil {
		return fmt.Errorf("nil manager")
	}
	if m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fmt.Errorf("manager is closed")
	}
	m.closeResourcesLocked()
	m.mu.Unlock()

	accounts, err := m.reg.ListAccounts(ctx, true)
	if err != nil {
		return fmt.Errorf("list accounts: %w", err)
	}
	accountErrs := make(map[string]string)
	for _, account := range accounts {
		folders, err := m.reg.ListFolders(ctx, account.ID, false)
		if err != nil {
			accountErrs[account.ID] = fmt.Sprintf("list folders: %v", err)
			continue
		}
		hasSelectable := false
		for _, folder := range folders {
			if folder.Selectable {
				hasSelectable = true
				break
			}
		}
		if hasSelectable {
			continue
		}
		name := account.DefaultMailbox
		if name == "" {
			name = "INBOX"
		}
		if err := m.reg.UpsertFolders(ctx, account.ID, []registry.MailboxInfo{{Name: name, Delimiter: "/", Attributes: []string{}}}); err != nil {
			accountErrs[account.ID] = fmt.Sprintf("create default folder: %v", err)
		}
	}
	return m.loadFromRegistry(ctx, accounts, accountErrs, false)
}

func (m *Manager) Discover(ctx context.Context) error {
	if m == nil || m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	accounts, err := m.reg.ListAccounts(ctx, true)
	if err != nil {
		return fmt.Errorf("list accounts: %w", err)
	}
	accountErrs := make(map[string]string)
	for _, account := range accounts {
		boxes, err := m.discover(ctx, account)
		if err != nil {
			accountErrs[account.ID] = fmt.Sprintf("discover folders: %v", err)
			continue
		}
		if err := m.reg.UpsertFolders(ctx, account.ID, boxes); err != nil {
			accountErrs[account.ID] = fmt.Sprintf("save folders: %v", err)
			continue
		}
		names := make([]string, 0, len(boxes))
		for _, box := range boxes {
			names = append(names, box.Name)
		}
		if err := m.reg.DeactivateMissingFolders(ctx, account.ID, names); err != nil {
			accountErrs[account.ID] = fmt.Sprintf("deactivate folders: %v", err)
		}
	}
	return m.loadFromRegistry(ctx, accounts, accountErrs, false)
}

func (m *Manager) loadFromRegistry(ctx context.Context, accounts []registry.Account, accountErrs map[string]string, closeExisting bool) error {
	ctx = m.effective(ctx)
	if closeExisting {
		m.mu.Lock()
		m.closeResourcesLocked()
		m.mu.Unlock()
	}
	stores := make(map[string]*store.Store, len(accounts))
	m.mu.RLock()
	for id, st := range m.stores {
		stores[id] = st
	}
	m.mu.RUnlock()
	for _, account := range accounts {
		if stores[account.ID] != nil {
			continue
		}
		st, err := store.Open(account.DBPath)
		if err != nil {
			accountErrs[account.ID] = fmt.Sprintf("open account database: %v", err)
			continue
		}
		stores[account.ID] = st
	}
	allFolders, err := m.reg.ListFolders(ctx, "", false)
	if err != nil {
		m.closeNewStores(stores)
		return fmt.Errorf("list folders: %w", err)
	}
	folderMap := make(map[FolderKey]registry.Folder, len(allFolders))
	for _, folder := range allFolders {
		folderMap[FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}] = folder
	}
	syncFolders, err := m.reg.ListFolders(ctx, "", true)
	if err != nil {
		m.closeNewStores(stores)
		return fmt.Errorf("list sync folders: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		m.closeNewStoresLocked(stores)
		return fmt.Errorf("manager is closed")
	}
	m.accounts = accounts
	m.accountByID = make(map[string]registry.Account, len(accounts))
	for _, account := range accounts {
		m.accountByID[account.ID] = account
	}
	m.accountErrs = accountErrs
	m.stores = stores
	m.folders = folderMap
	for _, folder := range syncFolders {
		key := FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}
		account, ok := m.accountByID[folder.AccountID]
		if !ok || stores[folder.AccountID] == nil {
			continue
		}
		if rt, found := m.runtimes[key]; found && rt != nil {
			rt.mu.Lock()
			rt.account = account
			rt.folder = folder
			rt.lastSyncedAt = folder.LastSyncedAt
			if folder.LastError != "" {
				rt.lastError = folder.LastError
			}
			if msg, found := accountErrs[folder.AccountID]; found {
				rt.err = msg
			}
			rt.mu.Unlock()
			continue
		}
		rt := m.offlineRuntime(account, folder, stores[folder.AccountID])
		if msg, found := accountErrs[folder.AccountID]; found {
			rt.err = msg
		}
		m.runtimes[key] = rt
	}
	if _, ok := folderMap[m.selected]; !ok {
		m.selected = initialSelection(accounts, folderMap)
	}
	return nil
}

func (m *Manager) offlineRuntime(account registry.Account, folder registry.Folder, st *store.Store) *runtime {
	limit := account.Limit
	if limit < 1 {
		limit = m.limit
	}
	preview := account.PreviewBytes
	if preview <= 0 {
		preview = m.previewBytes
	}
	svc := New(nil, st, m.blacklist, limit, preview)
	svc.SetIdentity(folder.Name, folder.UIDValidity)
	return &runtime{
		key:          FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name},
		account:      account,
		folder:       folder,
		service:      svc,
		lastSyncedAt: folder.LastSyncedAt,
		lastError:    folder.LastError,
	}
}

func (m *Manager) Compose(ctx context.Context, key FolderKey, uid uint32, kind string) (Draft, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return Draft{}, err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return Draft{}, m.failRuntime(rt, err)
	}
	account, err := m.account(ctx, key)
	if err != nil {
		return Draft{}, err
	}
	return rt.service.Compose(m.effective(ctx), kind, account.User, uid)
}

func (m *Manager) Send(ctx context.Context, key FolderKey, draft Draft) (SendResult, error) {
	account, err := m.account(ctx, key)
	if err != nil {
		return SendResult{}, err
	}
	cfg, err := app.SMTPConfig(account)
	if err != nil {
		return SendResult{}, err
	}
	from := strings.TrimSpace(draft.From)
	if from == "" {
		from = account.User
	}
	msg := smtpclient.Message{
		From:       from,
		To:         draft.To,
		Cc:         draft.Cc,
		Subject:    draft.Subject,
		Body:       draft.Body,
		InReplyTo:  draft.InReplyTo,
		References: draft.References,
		Raw:        []byte(draft.Raw),
		Resend:     draft.Resend,
	}
	for _, item := range draft.Attachments {
		msg.Attachments = append(msg.Attachments, smtpclient.Attachment{
			Filename:    item.Filename,
			ContentType: item.ContentType,
			Data:        item.Data,
		})
	}
	raw, err := smtpclient.Build(msg)
	if err != nil {
		return SendResult{}, err
	}
	sendCtx, cancel := context.WithTimeout(m.effective(ctx), sendTimeout)
	defer cancel()
	if err := smtpclient.Send(sendCtx, cfg, msg); err != nil {
		return SendResult{}, fmt.Errorf("send message: %w", err)
	}
	result := SendResult{Sent: true}
	rt, err := m.runtimeFor(key)
	if err != nil {
		result.Warning = fmt.Sprintf("sent but not saved to Sent: %v", err)
		return result, nil
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		result.Warning = fmt.Sprintf("sent but not saved to Sent: %v", m.failRuntime(rt, err))
		return result, nil
	}
	appendCtx, appendCancel := context.WithTimeout(m.effective(ctx), 20*time.Second)
	defer appendCancel()
	if err := rt.service.AppendSent(appendCtx, raw); err != nil {
		result.Warning = fmt.Sprintf("sent but not saved to Sent: %v", err)
		return result, nil
	}
	result.Saved = true
	return result, nil
}

func (m *Manager) account(ctx context.Context, key FolderKey) (registry.Account, error) {
	if m == nil || m.reg == nil {
		return registry.Account{}, fmt.Errorf("registry is nil")
	}
	if strings.TrimSpace(key.AccountID) == "" {
		m.mu.RLock()
		key.AccountID = m.selected.AccountID
		m.mu.RUnlock()
	}
	if strings.TrimSpace(key.AccountID) == "" {
		return registry.Account{}, fmt.Errorf("account is not selected")
	}
	return m.reg.GetAccount(m.effective(ctx), key.AccountID)
}

func (m *Manager) Resolve(key FolderKey) (FolderKey, error) {
	if m == nil {
		return FolderKey{}, fmt.Errorf("nil manager")
	}
	m.mu.RLock()
	selected := m.selected
	folders := m.folders
	m.mu.RUnlock()
	if key.AccountID == "" {
		key.AccountID = selected.AccountID
	}
	if key.Mailbox == "" {
		key.Mailbox = selected.Mailbox
	}
	if key.AccountID == "" || key.Mailbox == "" {
		return FolderKey{}, fmt.Errorf("no folder selected")
	}
	if folder, ok := folders[key]; ok {
		if !folder.Selectable {
			return FolderKey{}, fmt.Errorf("folder %s/%s is not selectable", key.AccountID, key.Mailbox)
		}
		return key, nil
	}
	if m.reg != nil {
		folder, err := m.reg.GetFolder(m.ctx, key.AccountID, key.Mailbox)
		if err == nil {
			if !folder.Selectable {
				return FolderKey{}, fmt.Errorf("folder %s/%s is not selectable", key.AccountID, key.Mailbox)
			}
			return key, nil
		}
	}
	return FolderKey{}, fmt.Errorf("unknown folder %s/%s", key.AccountID, key.Mailbox)
}

func (m *Manager) ensureSource(ctx context.Context, rt *runtime) error {
	if m == nil || rt == nil {
		return fmt.Errorf("folder is unavailable")
	}
	if m.factory == nil {
		return fmt.Errorf("source factory is nil")
	}
	rt.mu.Lock()
	if rt.err != "" {
		message := rt.err
		rt.mu.Unlock()
		return fmt.Errorf("folder %s/%s: %s", rt.key.AccountID, rt.key.Mailbox, message)
	}
	cached := rt.source
	rt.mu.Unlock()

	if cached != nil {
		alive := cached.Alive()
		if alive {
			alive = cached.Ping(ctx) == nil
		}
		if alive {
			return nil
		}
		_ = cached.Close()
		rt.mu.Lock()
		if rt.source == cached {
			rt.source = nil
			if rt.service != nil {
				rt.service.SetSource(nil)
			}
		}
		rt.mu.Unlock()
	}

	source, err := m.factory(ctx, rt.account, rt.key.Mailbox)
	if err != nil {
		return fmt.Errorf("open folder %s/%s: %w", rt.key.AccountID, rt.key.Mailbox, err)
	}
	m.mu.RLock()
	st := m.stores[rt.account.ID]
	m.mu.RUnlock()
	rt.mu.Lock()
	if rt.source != nil {
		rt.mu.Unlock()
		_ = source.Close()
		return nil
	}
	rt.source = source
	if rt.service == nil && st != nil {
		limit := rt.account.Limit
		if limit < 1 {
			limit = m.limit
		}
		preview := rt.account.PreviewBytes
		if preview <= 0 {
			preview = m.previewBytes
		}
		rt.service = New(source, st, m.blacklist, limit, preview)
		rt.service.SetIdentity(rt.key.Mailbox, rt.folder.UIDValidity)
	} else if rt.service != nil {
		rt.service.SetSource(source)
	}
	service := rt.service
	rt.mu.Unlock()
	if service == nil {
		rt.mu.Lock()
		rt.source = nil
		rt.mu.Unlock()
		_ = source.Close()
		return fmt.Errorf("folder %s/%s account store is unavailable", rt.key.AccountID, rt.key.Mailbox)
	}
	return nil
}

func (m *Manager) failRuntime(rt *runtime, err error) error {
	var key FolderKey
	if rt != nil {
		key = rt.key
		rt.mu.Lock()
		rt.syncing = false
		rt.loading = false
		rt.lastError = err.Error()
		rt.mu.Unlock()
		m.emitFolderStatus(rt)
	}
	m.notify("mail.error", map[string]any{
		"account_id": key.AccountID,
		"mailbox":    key.Mailbox,
		"message":    err.Error(),
	})
	return err
}

func (m *Manager) closeNewStores(stores map[string]*store.Store) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeNewStoresLocked(stores)
}

func (m *Manager) closeNewStoresLocked(stores map[string]*store.Store) {
	for id, st := range stores {
		if st != nil && m.stores[id] != st {
			_ = st.Close()
		}
	}
}
