package mail

import (
	"context"
	"fmt"
	"strings"

	"merhabmail/internal/registry"
)

func (m *Manager) CreateFolder(ctx context.Context, accountID, name string) (FolderStatus, error) {
	if m == nil || m.reg == nil {
		return FolderStatus{}, fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	name = strings.TrimSpace(name)
	if name == "" {
		return FolderStatus{}, fmt.Errorf("folder name is required")
	}
	account, err := m.account(ctx, FolderKey{AccountID: accountID})
	if err != nil {
		return FolderStatus{}, err
	}
	if m.factory == nil {
		return FolderStatus{}, fmt.Errorf("source factory is nil")
	}
	lock := m.accountLock(account.ID)
	lock.Lock()
	defer lock.Unlock()
	mailbox := account.DefaultMailbox
	if mailbox == "" {
		mailbox = "INBOX"
	}
	src, err := m.acquireSource(ctx, account, mailbox)
	if err != nil {
		return FolderStatus{}, err
	}
	if err := src.CreateMailbox(ctx, name); err != nil {
		return FolderStatus{}, fmt.Errorf("create folder %q: %w", name, err)
	}
	info := registry.MailboxInfo{Name: name, Delimiter: "/", Attributes: []string{}}
	if boxes, listErr := src.Mailboxes(ctx); listErr == nil {
		for _, box := range boxes {
			if box.Name == name {
				info.Delimiter = box.Delimiter
				info.Attributes = append([]string(nil), box.Attributes...)
				break
			}
		}
	}
	if err := m.reg.UpsertFolders(ctx, account.ID, []registry.MailboxInfo{info}); err != nil {
		return FolderStatus{}, fmt.Errorf("save folder %q: %w", name, err)
	}
	folders, err := m.reg.ListFolders(ctx, "", false)
	if err != nil {
		return FolderStatus{}, err
	}
	folderMap := make(map[FolderKey]registry.Folder, len(folders))
	for _, folder := range folders {
		folderMap[FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}] = folder
	}
	m.mu.Lock()
	m.folders = folderMap
	selected := m.selected
	m.mu.Unlock()
	folder, ok := folderMap[FolderKey{AccountID: account.ID, Mailbox: name}]
	if !ok {
		return FolderStatus{}, fmt.Errorf("folder %q was not saved", name)
	}
	return m.folderStatus(folder, selected), nil
}
