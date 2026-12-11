package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"merhabmail/internal/config"
	"merhabmail/internal/mail"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"
)

type handler func(context.Context, json.RawMessage) (any, error)

func (b *Bridge) handlers() map[string]handler {
	return map[string]handler{
		MethodRefresh: func(ctx context.Context, raw json.RawMessage) (any, error) {
			p, err := decodeFolder(raw)
			if err != nil {
				return nil, err
			}
			return b.mgr.Refresh(ctx, p.Key())
		},
		MethodMore: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p MoreParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.More(ctx, p.Key(), p.Count)
		},
		MethodList: func(ctx context.Context, raw json.RawMessage) (any, error) {
			p, err := decodeFolder(raw)
			if err != nil {
				return nil, err
			}
			return b.mgr.List(ctx, p.Key())
		},
		MethodSearch: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p SearchParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.Search(ctx, p.Key(), p.Query)
		},
		MethodShow: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ShowParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.Show(ctx, p.Key(), p.UID)
		},
		MethodFetchAll: func(ctx context.Context, raw json.RawMessage) (any, error) {
			p, err := decodeFolder(raw)
			if err != nil {
				return nil, err
			}
			err = b.mgr.FetchAllInteractive(ctx, p.Key())
			if err == mail.ErrSyncPreempted {
				err = nil
			}
			return map[string]bool{"started": true}, err
		},
		MethodAttachmentDownload: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AttachmentDownloadParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			path, err := b.mgr.DownloadAttachment(ctx, p.Key(), p.UID, p.AttachmentID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"path": path}, nil
		},
		MethodAttachmentPick: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return pickAttachments(ctx)
		},
		MethodUnread: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ShowParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if err := b.mgr.MarkUnread(ctx, p.Key(), p.UID); err != nil {
				return nil, err
			}
			b.notifyChanged(p.Key())
			return nil, nil
		},
		MethodArchive: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ShowParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if err := b.mgr.Archive(ctx, p.Key(), p.UID); err != nil {
				return nil, err
			}
			key := p.Key()
			b.notify("mail.archived", b.folderUID(key, p.UID))
			b.notifyChanged(key)
			return nil, nil
		},
		MethodDelete: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ShowParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if err := b.mgr.Delete(ctx, p.Key(), p.UID); err != nil {
				return nil, err
			}
			key := p.Key()
			b.notify("mail.deleted", b.folderUID(key, p.UID))
			b.notifyChanged(key)
			return nil, nil
		},
		MethodMove: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p MoveParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			key := p.Key()
			if err := b.mgr.Move(ctx, key, p.UID, p.Target); err != nil {
				return nil, err
			}
			b.notify("mail.moved", map[string]any{
				"account_id": key.AccountID,
				"mailbox":    key.Mailbox,
				"uid":        p.UID,
				"target":     p.Target,
			})
			b.notifyChanged(key)
			return nil, nil
		},
		MethodReadMany: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ReadManyParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if len(p.UIDs) == 0 {
				return map[string]int{"count": 0}, nil
			}
			if err := b.mgr.SetRead(ctx, p.Key(), p.UIDs, p.Read); err != nil {
				return nil, err
			}
			b.notifyChanged(p.Key())
			return map[string]int{"count": len(p.UIDs)}, nil
		},
		MethodDeleteMany: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p UIDListParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if len(p.UIDs) == 0 {
				return map[string]int{"count": 0}, nil
			}
			if err := b.mgr.DeleteMany(ctx, p.Key(), p.UIDs); err != nil {
				return nil, err
			}
			b.notifyChanged(p.Key())
			return map[string]int{"count": len(p.UIDs)}, nil
		},
		MethodArchiveMany: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p UIDListParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if len(p.UIDs) == 0 {
				return map[string]int{"count": 0}, nil
			}
			if err := b.mgr.ArchiveMany(ctx, p.Key(), p.UIDs); err != nil {
				return nil, err
			}
			b.notifyChanged(p.Key())
			return map[string]int{"count": len(p.UIDs)}, nil
		},
		MethodMoveMany: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p MoveManyParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if len(p.UIDs) == 0 {
				return map[string]int{"count": 0}, nil
			}
			if err := b.mgr.MoveMany(ctx, p.Key(), p.UIDs, p.Target); err != nil {
				return nil, err
			}
			b.notifyChanged(p.Key())
			return map[string]any{"count": len(p.UIDs), "target": p.Target}, nil
		},
		MethodCompose: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ComposeParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.Compose(ctx, p.Key(), p.UID, p.Kind)
		},
		MethodSend: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p SendParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			result, err := b.mgr.Send(ctx, p.Key(), p.Draft)
			if err != nil {
				return nil, err
			}
			key := p.Key()
			b.notify("mail.sent", map[string]any{
				"account_id": key.AccountID,
				"mailbox":    key.Mailbox,
				"ok":         true,
				"saved":      result.Saved,
				"warning":    result.Warning,
			})
			return result, nil
		},
		MethodFolders: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Folders(ctx)
		},
		MethodFolderCreate: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p FolderCreateParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			folder, err := b.mgr.CreateFolder(ctx, p.AccountID, p.Name)
			if err != nil {
				return nil, err
			}
			if folders, listErr := b.mgr.Folders(b.ctx); listErr == nil {
				b.notify("mail.folders.changed", folders)
			}
			return folder, nil
		},
		MethodMailboxes: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Folders(ctx)
		},
		MethodSelect: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p SelectParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			status, err := b.mgr.Select(ctx, p.AccountID, p.Mailbox)
			if err != nil {
				return nil, err
			}
			b.notify("mail.folder.status", status)
			return status, nil
		},
		MethodSync: func(_ context.Context, raw json.RawMessage) (any, error) {
			var p SyncParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if p.All {
				return map[string]bool{"started": true}, b.mgr.EnqueueAll()
			}
			return map[string]bool{"started": true}, b.mgr.EnqueueSync(p.Key())
		},
		MethodAccounts: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Accounts(ctx)
		},
		MethodAccountsAdd: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AccountAddParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.addAccount(ctx, p)
		},
		MethodAccountsRemove: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AccountRemoveParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.removeAccount(ctx, p.AccountID)
		},
		MethodAccountsUpdate: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AccountUpdateParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.updateAccount(ctx, p)
		},
		MethodAccountsSetPass: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AccountSetPasswordParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if strings.TrimSpace(p.AccountID) == "" {
				return nil, fmt.Errorf("account_id is required")
			}
			if strings.TrimSpace(p.Password) == "" {
				return nil, fmt.Errorf("password is required")
			}
			if err := secret.StorePassword(strings.TrimSpace(p.AccountID), p.Password); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true}, nil
		},
		MethodStats: func(ctx context.Context, raw json.RawMessage) (any, error) {
			p, err := decodeFolder(raw)
			if err != nil {
				return nil, err
			}
			return b.mgr.Stats(ctx, p.Key())
		},
		MethodStatus: func(context.Context, json.RawMessage) (any, error) {
			return b.mgr.Status(), nil
		},
		MethodBlacklistList: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Blacklist(ctx)
		},
		MethodBlacklistAdd: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p BlacklistParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.AddBlacklist(ctx, p.Kind, p.Value)
		},
		MethodBlacklistRemove: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p BlacklistParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.RemoveBlacklist(ctx, p.Kind, p.Value)
		},
		MethodContactList: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Contacts(ctx)
		},
		MethodContactAdd: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ContactParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.AddContact(ctx, p.Email, p.Name)
		},
		MethodContactRemove: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ContactParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if err := b.mgr.RemoveContact(ctx, p.Email); err != nil {
				return nil, err
			}
			return map[string]bool{"removed": true}, nil
		},
		MethodContactSearch: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ContactParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			return b.mgr.SearchContacts(ctx, p.Query)
		},
		MethodAgentSend: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AgentSendParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			sessionID, err := b.agent.Send(ctx, p.Text, p.Context)
			if err != nil {
				return nil, err
			}
			return map[string]any{"accepted": true, "session_id": sessionID}, nil
		},
		MethodAgentAbort: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			if err := b.agent.Abort(ctx); err != nil {
				return nil, err
			}
			return map[string]bool{"aborted": true}, nil
		},
		MethodAgentReset: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			b.agent.Reset()
			return map[string]bool{"reset": true}, nil
		},
		MethodAgentAnswer: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AgentAnswerParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			if err := b.agent.AnswerQuestion(ctx, p.ID, p.Answers); err != nil {
				return nil, err
			}
			return map[string]bool{"answered": true}, nil
		},
		MethodAgentQuestionSkip: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AgentQuestionSkipParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			if err := b.agent.RejectQuestion(ctx, p.ID); err != nil {
				return nil, err
			}
			return map[string]bool{"rejected": true}, nil
		},
		MethodAgentPermission: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p AgentPermissionParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if b.agent == nil {
				return nil, fmt.Errorf("agent is not available")
			}
			if err := b.agent.ReplyPermission(ctx, p.SessionID, p.ID, p.Response); err != nil {
				return nil, err
			}
			return map[string]bool{"answered": true}, nil
		},
		MethodToolsList: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return b.mgr.Registry().CustomTools(ctx)
		},
		MethodToolsToggle: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ToolToggleParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			if err := b.mgr.Registry().SetCustomToolEnabled(ctx, p.Name, p.Enabled); err != nil {
				return nil, err
			}
			return map[string]any{"name": p.Name, "enabled": p.Enabled}, nil
		},
		MethodToolsRemove: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var p ToolNameParams
			if err := decode(raw, &p); err != nil {
				return nil, err
			}
			reg := b.mgr.Registry()
			tool, found, err := reg.CustomTool(ctx, p.Name)
			if err != nil {
				return nil, err
			}
			if err := reg.RemoveCustomTool(ctx, p.Name); err != nil {
				return nil, err
			}
			if found && strings.TrimSpace(tool.ScriptPath) != "" {
				_ = os.Remove(tool.ScriptPath)
			}
			return map[string]any{"name": p.Name}, nil
		},
	}
}

func decode(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	return json.Unmarshal(raw, dst)
}

func decodeFolder(raw json.RawMessage) (FolderParams, error) {
	var p FolderParams
	if err := decode(raw, &p); err != nil {
		return FolderParams{}, err
	}
	return p, nil
}

func (b *Bridge) folderUID(key mail.FolderKey, uid uint32) map[string]any {
	return map[string]any{
		"account_id": key.AccountID,
		"mailbox":    key.Mailbox,
		"uid":        uid,
	}
}

func (b *Bridge) reloadAfterAccounts(ctx context.Context) error {
	if b.mgr == nil {
		return fmt.Errorf("manager is not ready")
	}
	if err := b.mgr.Reload(ctx); err != nil {
		return err
	}
	if folders, err := b.mgr.Folders(ctx); err == nil {
		b.notify("mail.folders.changed", folders)
	}
	b.notify("app.ready", b.mgr.Status())
	return nil
}

func (b *Bridge) addAccount(ctx context.Context, p AccountAddParams) (any, error) {
	if b.mgr == nil {
		return nil, fmt.Errorf("manager is not ready")
	}
	reg := b.mgr.Registry()
	if reg == nil {
		return nil, fmt.Errorf("registry is not ready")
	}
	provider := strings.ToLower(strings.TrimSpace(p.Provider))
	user := strings.TrimSpace(p.User)
	pass := p.Password
	if user == "" {
		return nil, fmt.Errorf("username is required")
	}
	if strings.TrimSpace(pass) == "" {
		return nil, fmt.Errorf("password is required")
	}
	host := ""
	port := 993
	sec := config.SecurityTLS
	smtpHost := ""
	smtpPort := 587
	smtpSec := config.SecurityStartTLS
	name := strings.TrimSpace(p.Name)
	switch provider {
	case "merhab", "mail.merhab.com", "merhab.com":
		host = config.DefaultHost
		port = config.DefaultPort
		sec = config.SecurityTLS
		smtpHost = config.DefaultHost
		smtpPort = config.DefaultSMTPPort
		smtpSec = config.SecurityStartTLS
		if name == "" {
			name = user
		}
	case "gmail":
		host = "imap.gmail.com"
		port = 993
		sec = config.SecurityTLS
		smtpHost = "smtp.gmail.com"
		smtpPort = 587
		smtpSec = config.SecurityStartTLS
		if name == "" {
			name = "Gmail"
		}
	default:
		return nil, fmt.Errorf("provider must be merhab or gmail")
	}
	id := registry.AccountID(user, host)
	st := b.mgr.Status()
	cfgDir := st.ConfigDir
	if cfgDir == "" {
		return nil, fmt.Errorf("config dir is empty")
	}
	accDir := filepath.Join(cfgDir, "accounts")
	_ = os.MkdirAll(accDir, 0o700)
	dbPath := registry.AccountDBPath(accDir, id)
	acc := registry.Account{
		ID:             id,
		Name:           name,
		Host:           host,
		Port:           port,
		User:           user,
		Security:       sec,
		SMTPHost:       smtpHost,
		SMTPPort:       smtpPort,
		SMTPSecurity:   smtpSec,
		SMTPUser:       user,
		DefaultMailbox: config.DefaultMailbox,
		KeyringAccount: user,
		DBPath:         dbPath,
		Limit:          config.DefaultLimit,
		PreviewBytes:   config.DefaultPreview,
		Enabled:        true,
		AuthType:       registry.AuthPassword,
	}
	created, err := reg.UpsertAccount(ctx, acc)
	if err != nil {
		return nil, err
	}
	if err := secret.StorePassword(id, pass); err != nil {
		_ = reg.DeleteAccount(ctx, id)
		return nil, err
	}
	if err := b.reloadAfterAccounts(ctx); err != nil {
		return created, nil
	}
	return created, nil
}

func (b *Bridge) removeAccount(ctx context.Context, accountID string) (any, error) {
	if b.mgr == nil {
		return nil, fmt.Errorf("manager is not ready")
	}
	reg := b.mgr.Registry()
	if reg == nil {
		return nil, fmt.Errorf("registry is not ready")
	}
	id := strings.TrimSpace(accountID)
	if id == "" {
		return nil, fmt.Errorf("account_id is required")
	}
	acc, err := reg.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := reg.DeleteAccount(ctx, id); err != nil {
		return nil, err
	}
	// delete db files
	if strings.TrimSpace(acc.DBPath) != "" {
		_ = os.Remove(acc.DBPath)
		_ = os.Remove(acc.DBPath + "-wal")
		_ = os.Remove(acc.DBPath + "-shm")
	}
	_ = secret.DeletePassword(acc.ID, acc.KeyringAccount)
	_ = secret.DeleteRefreshToken(acc.ID)
	if err := b.reloadAfterAccounts(ctx); err != nil {
		return map[string]any{"deleted": true, "reload_error": err.Error()}, nil
	}
	return map[string]any{"deleted": true}, nil
}

func (b *Bridge) updateAccount(ctx context.Context, p AccountUpdateParams) (any, error) {
	if b.mgr == nil {
		return nil, fmt.Errorf("manager is not ready")
	}
	reg := b.mgr.Registry()
	if reg == nil {
		return nil, fmt.Errorf("registry is not ready")
	}
	id := strings.TrimSpace(p.AccountID)
	if id == "" {
		return nil, fmt.Errorf("account_id is required")
	}
	acc, err := reg.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Name) != "" {
		acc.Name = strings.TrimSpace(p.Name)
	}
	if strings.TrimSpace(p.DefaultMailbox) != "" {
		acc.DefaultMailbox = strings.TrimSpace(p.DefaultMailbox)
	}
	updated, err := reg.UpsertAccount(ctx, acc)
	if err != nil {
		return nil, err
	}
	if err := b.reloadAfterAccounts(ctx); err != nil {
		return updated, nil
	}
	return updated, nil
}

func (b *Bridge) notifyChanged(key mail.FolderKey) {
	resolved, err := b.mgr.Resolve(key)
	if err != nil {
		return
	}
	stats, err := b.mgr.Stats(context.Background(), resolved)
	if err != nil {
		stats = mail.Stats{}
	}
	b.notify("mail.changed", map[string]any{
		"account_id": resolved.AccountID,
		"mailbox":    resolved.Mailbox,
		"count":      stats.Important,
		"stats":      stats,
	})
}

func pickAttachments(ctx context.Context) ([]mail.DraftAttachment, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("attachment picker requires macOS")
	}
	pickCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	script := `set chosen to choose file with multiple selections allowed
set paths to {}
repeat with item in chosen
	set end of paths to POSIX path of item
end repeat
set AppleScript's text item delimiters to linefeed
return paths as text`
	cmd := exec.CommandContext(pickCtx, "osascript", "-e", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		message := stderr.String()
		if strings.Contains(message, "User canceled") || strings.Contains(message, "-128") {
			return []mail.DraftAttachment{}, nil
		}
		if strings.TrimSpace(message) == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("choose attachments: %s", strings.TrimSpace(message))
	}
	paths := make([]string, 0)
	for _, line := range strings.Split(string(out), "\n") {
		if path := strings.TrimSpace(line); path != "" {
			paths = append(paths, path)
		}
	}
	return mail.LoadAttachments(paths)
}
