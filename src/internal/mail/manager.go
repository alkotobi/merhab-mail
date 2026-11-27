package mail

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"merhabmail/internal/config"
	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"
	"merhabmail/internal/store"
)

const (
	syncTimeout   = 5 * time.Minute
	closeWait     = 2 * time.Second
	syncQueueSize = 256
)

type FolderKey struct {
	AccountID string `json:"account_id"`
	Mailbox   string `json:"mailbox"`
}

type FolderStatus struct {
	FolderKey
	AccountName  string   `json:"account_name"`
	Delimiter    string   `json:"delimiter"`
	Attributes   []string `json:"attributes"`
	Selected     bool     `json:"selected"`
	SyncEnabled  bool     `json:"sync_enabled"`
	Syncing      bool     `json:"syncing"`
	Loading      bool     `json:"loading"`
	Error        string   `json:"error"`
	LastSyncedAt int64    `json:"last_synced_at"`
	Stats        Stats    `json:"stats"`
}

type SourceFactory func(ctx context.Context, account registry.Account, mailbox string) (imapclient.Source, error)

type Manager struct {
	ctx          context.Context
	cancel       context.CancelFunc
	reg          *registry.DB
	blacklist    *filter.List
	factory      SourceFactory
	limit        int
	previewBytes int

	mu          sync.RWMutex
	accounts    []registry.Account
	accountByID map[string]registry.Account
	accountErrs map[string]string
	stores      map[string]*store.Store
	folders     map[FolderKey]registry.Folder
	runtimes    map[FolderKey]*runtime
	selected    FolderKey
	notifier    func(event string, props any)
	queued      map[FolderKey]bool
	closed      bool

	queue     chan FolderKey
	wg        sync.WaitGroup
	workers   sync.Once
	closeOnce sync.Once
}

type runtime struct {
	key     FolderKey
	account registry.Account
	folder  registry.Folder
	source  imapclient.Source
	service *Service
	err     string

	mu           sync.Mutex
	syncing      bool
	loading      bool
	lastError    string
	lastSyncedAt int64
}

func NewManager(ctx context.Context, reg *registry.DB, blacklist *filter.List, factory SourceFactory, limit, previewBytes int) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	if blacklist == nil {
		blacklist = filter.New()
	}
	if limit < 1 {
		limit = config.DefaultLimit
	}
	if previewBytes < 0 {
		previewBytes = 0
	}
	return &Manager{
		ctx:          ctx,
		cancel:       cancel,
		reg:          reg,
		blacklist:    blacklist,
		factory:      factory,
		limit:        limit,
		previewBytes: previewBytes,
		accountByID:  make(map[string]registry.Account),
		accountErrs:  make(map[string]string),
		stores:       make(map[string]*store.Store),
		folders:      make(map[FolderKey]registry.Folder),
		runtimes:     make(map[FolderKey]*runtime),
		queued:       make(map[FolderKey]bool),
		queue:        make(chan FolderKey, syncQueueSize),
	}
}

func (m *Manager) SetNotifier(fn func(event string, props any)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifier = fn
	m.mu.Unlock()
}

func (m *Manager) Load(ctx context.Context) error {
	if m == nil {
		return fmt.Errorf("nil manager")
	}
	if m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	if m.factory == nil {
		return fmt.Errorf("source factory is nil")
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
	stores := make(map[string]*store.Store, len(accounts))
	accountByID := make(map[string]registry.Account, len(accounts))
	accountErrs := make(map[string]string)
	runtimes := make(map[FolderKey]*runtime)
	committed := false
	defer func() {
		if committed {
			return
		}
		for _, rt := range runtimes {
			if rt.source != nil {
				_ = rt.source.Close()
			}
		}
		for _, st := range stores {
			_ = st.Close()
		}
	}()

	for _, account := range accounts {
		accountByID[account.ID] = account
		st, err := store.Open(account.DBPath)
		if err != nil {
			accountErrs[account.ID] = fmt.Sprintf("open account database: %v", err)
			continue
		}
		stores[account.ID] = st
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

	allFolders, err := m.reg.ListFolders(ctx, "", false)
	if err != nil {
		return fmt.Errorf("list folders: %w", err)
	}
	folderMap := make(map[FolderKey]registry.Folder, len(allFolders))
	for _, folder := range allFolders {
		folderMap[FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}] = folder
	}
	syncFolders, err := m.reg.ListFolders(ctx, "", true)
	if err != nil {
		return fmt.Errorf("list sync folders: %w", err)
	}
	for _, folder := range syncFolders {
		account, ok := accountByID[folder.AccountID]
		if !ok {
			continue
		}
		rt := &runtime{
			key:          FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name},
			account:      account,
			folder:       folder,
			lastSyncedAt: folder.LastSyncedAt,
			lastError:    folder.LastError,
		}
		if msg, found := accountErrs[account.ID]; found {
			rt.err = msg
		}
		if st := stores[account.ID]; st != nil && rt.err == "" {
			src, err := m.factory(ctx, account, folder.Name)
			if err != nil {
				rt.err = fmt.Sprintf("open folder: %v", err)
			} else {
				rt.source = src
				limit := account.Limit
				if limit < 1 {
					limit = m.limit
				}
				preview := account.PreviewBytes
				if preview <= 0 {
					preview = m.previewBytes
				}
				rt.service = New(src, st, m.blacklist, limit, preview)
			}
		}
		runtimes[rt.key] = rt
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fmt.Errorf("manager is closed")
	}
	m.accounts = accounts
	m.accountByID = accountByID
	m.accountErrs = accountErrs
	m.stores = stores
	m.folders = folderMap
	m.runtimes = runtimes
	m.selected = initialSelection(accounts, folderMap)
	m.mu.Unlock()
	committed = true
	return nil
}

func (m *Manager) discover(ctx context.Context, account registry.Account) ([]registry.MailboxInfo, error) {
	src, err := m.factory(ctx, account, account.DefaultMailbox)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	boxes, err := src.Mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]registry.MailboxInfo, 0, len(boxes))
	for _, box := range boxes {
		if box.Name == "" {
			continue
		}
		out = append(out, registry.MailboxInfo{
			Name:       box.Name,
			Delimiter:  box.Delimiter,
			Attributes: append([]string(nil), box.Attributes...),
		})
	}
	return out, nil
}

func (m *Manager) Status() Status {
	var out Status
	if m == nil {
		return out
	}
	if m.reg != nil {
		out.CentralDBPath = m.reg.Path()
	}
	m.mu.RLock()
	accounts := append([]registry.Account(nil), m.accounts...)
	selected := m.selected
	m.mu.RUnlock()
	if len(accounts) == 0 && m.reg != nil {
		if listed, err := m.reg.ListAccounts(m.ctx, true); err == nil {
			accounts = listed
		}
	}
	var account registry.Account
	if len(accounts) > 0 {
		account = accounts[0]
		for _, candidate := range accounts {
			if candidate.ID == selected.AccountID {
				account = candidate
				break
			}
		}
	}
	out.AccountID = account.ID
	out.AccountName = account.Name
	out.Host = account.Host
	out.User = account.User
	out.Security = account.Security
	out.Mailbox = selected.Mailbox
	if out.Mailbox == "" {
		out.Mailbox = account.DefaultMailbox
	}
	dir := configDirFromDB(account.DBPath)
	out.ConfigDir = dir
	if dir == "" {
		if fallback, err := config.Dir(); err == nil {
			out.ConfigDir = fallback
			dir = fallback
		}
	}
	if dir != "" {
		out.BlacklistPath = filepath.Join(dir, "blacklist.json")
	}
	out.DBPath = account.DBPath
	out.AccountDBPath = account.DBPath
	if account.KeyringAccount != "" {
		ready, _ := secret.Exists(account.KeyringAccount)
		out.PasswordReady = ready
	}
	return out
}

func (m *Manager) Accounts(ctx context.Context) ([]registry.Account, error) {
	if m == nil || m.reg == nil {
		return nil, fmt.Errorf("registry is nil")
	}
	return m.reg.ListAccounts(m.effective(ctx), true)
}

func (m *Manager) Folders(ctx context.Context) ([]FolderStatus, error) {
	if m == nil || m.reg == nil {
		return nil, fmt.Errorf("registry is nil")
	}
	folders, err := m.reg.ListFolders(m.effective(ctx), "", false)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	selected := m.selected
	m.mu.RUnlock()
	out := make([]FolderStatus, 0, len(folders))
	for _, folder := range folders {
		out = append(out, m.folderStatus(folder, selected))
	}
	return out, nil
}

func (m *Manager) Select(ctx context.Context, accountID, mailbox string) (FolderStatus, error) {
	if m == nil || m.reg == nil {
		return FolderStatus{}, fmt.Errorf("registry is nil")
	}
	key, err := m.Resolve(FolderKey{AccountID: accountID, Mailbox: mailbox})
	if err != nil {
		return FolderStatus{}, err
	}
	m.mu.Lock()
	m.selected = key
	m.mu.Unlock()
	folder, err := m.reg.GetFolder(m.effective(ctx), key.AccountID, key.Mailbox)
	if err != nil {
		return FolderStatus{FolderKey: key, Selected: true}, nil
	}
	return m.folderStatus(folder, key), nil
}

func (m *Manager) List(ctx context.Context, key FolderKey) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	return rt.service.List(m.effective(ctx))
}

func (m *Manager) Search(ctx context.Context, key FolderKey, query string) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	return rt.service.Search(m.effective(ctx), query)
}

func (m *Manager) Show(ctx context.Context, key FolderKey, uid uint32) (Detail, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return Detail{}, err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return Detail{}, m.failRuntime(rt, err)
	}
	return rt.service.Show(m.effective(ctx), uid)
}

func (m *Manager) MarkUnread(ctx context.Context, key FolderKey, uid uint32) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return m.failRuntime(rt, err)
	}
	return rt.service.MarkUnread(m.effective(ctx), uid)
}

func (m *Manager) Archive(ctx context.Context, key FolderKey, uid uint32) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return m.failRuntime(rt, err)
	}
	return rt.service.Archive(m.effective(ctx), uid)
}

func (m *Manager) Move(ctx context.Context, key FolderKey, uid uint32, target string) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	if m.reg != nil {
		folder, err := m.reg.GetFolder(m.effective(ctx), key.AccountID, strings.TrimSpace(target))
		if err != nil {
			return fmt.Errorf("target folder %q: %w", target, err)
		}
		if !folder.Selectable {
			return fmt.Errorf("target folder %q is not selectable", target)
		}
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return m.failRuntime(rt, err)
	}
	return rt.service.Move(m.effective(ctx), uid, target)
}

func (m *Manager) Delete(ctx context.Context, key FolderKey, uid uint32) error {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return m.failRuntime(rt, err)
	}
	return rt.service.DeleteMessage(m.effective(ctx), uid)
}

func (m *Manager) Stats(ctx context.Context, key FolderKey) (Stats, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return Stats{}, err
	}
	_ = ctx
	return rt.service.Stats(), nil
}

func (m *Manager) More(ctx context.Context, key FolderKey, count int) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	if err := m.ensureSource(m.effective(ctx), rt); err != nil {
		return nil, m.failRuntime(rt, err)
	}
	return rt.service.More(m.effective(ctx), count)
}

func (m *Manager) Refresh(ctx context.Context, key FolderKey) ([]Message, error) {
	rt, err := m.runtimeFor(key)
	if err != nil {
		return nil, err
	}
	ctx = m.effective(ctx)
	key = rt.key

	rt.mu.Lock()
	previousSync := rt.lastSyncedAt
	if previousSync == 0 {
		previousSync = rt.folder.LastSyncedAt
	}
	rt.syncing = true
	rt.loading = !serviceReady(rt.service)
	rt.lastError = ""
	rt.mu.Unlock()
	rt.mu.Lock()
	rt.err = ""
	rt.mu.Unlock()
	m.emitFolderStatus(rt)

	if err := m.ensureSource(ctx, rt); err != nil {
		return nil, m.failRuntime(rt, err)
	}
	messages, refreshErr := rt.service.Refresh(ctx)
	state := m.refreshState(ctx, rt, previousSync)
	state.LastSyncedAt = previousSync
	if refreshErr == nil {
		state.LastSyncedAt = time.Now().Unix()
	} else {
		state.LastError = refreshErr.Error()
	}
	if err := m.reg.SetFolderSyncState(ctx, key.AccountID, key.Mailbox, state); err != nil && refreshErr == nil {
		refreshErr = fmt.Errorf("save folder sync state: %w", err)
		state.LastError = refreshErr.Error()
		_ = m.reg.SetFolderSyncState(ctx, key.AccountID, key.Mailbox, state)
	}

	rt.mu.Lock()
	rt.syncing = false
	rt.loading = false
	rt.lastSyncedAt = state.LastSyncedAt
	rt.lastError = state.LastError
	rt.mu.Unlock()
	m.emitFolderStatus(rt)
	if refreshErr == nil {
		m.rememberContacts(ctx, rt.account.User, messages)
	}

	if refreshErr != nil {
		m.notify("mail.error", map[string]any{
			"account_id": key.AccountID,
			"mailbox":    key.Mailbox,
			"message":    refreshErr.Error(),
		})
		return nil, refreshErr
	}
	m.notify("mail.changed", map[string]any{
		"account_id": key.AccountID,
		"mailbox":    key.Mailbox,
		"count":      len(messages),
		"stats":      rt.service.Stats(),
	})
	return messages, nil
}

func (m *Manager) refreshState(ctx context.Context, rt *runtime, fallbackSyncedAt int64) registry.FolderSyncState {
	state := registry.FolderSyncState{
		UIDValidity:  rt.folder.UIDValidity,
		UIDCount:     rt.folder.UIDCount,
		LastSyncedAt: fallbackSyncedAt,
		LastError:    "",
	}
	if rt.source == nil {
		return state
	}
	if validity, err := rt.source.UIDValidity(ctx); err == nil {
		state.UIDValidity = validity
	}
	if uids, err := rt.source.UIDs(ctx); err == nil {
		state.UIDCount = len(uids)
	}
	return state
}

func (m *Manager) Blacklist(ctx context.Context) ([]filter.Entry, error) {
	if m == nil || m.reg == nil {
		return nil, fmt.Errorf("registry is nil")
	}
	return m.reg.Blacklist(m.effective(ctx))
}

func (m *Manager) AddBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	if m == nil || m.reg == nil {
		return filter.Entry{}, fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	entry, err := m.reg.AddBlacklist(ctx, kind, value)
	if err != nil {
		return filter.Entry{}, err
	}
	entries, err := m.reg.Blacklist(ctx)
	if err != nil {
		return entry, err
	}
	return entry, m.applyBlacklist(ctx, entries, entry)
}

func (m *Manager) RemoveBlacklist(ctx context.Context, kind, value string) (filter.Entry, error) {
	if m == nil || m.reg == nil {
		return filter.Entry{}, fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	entry, err := m.reg.RemoveBlacklist(ctx, kind, value)
	if err != nil {
		return filter.Entry{}, err
	}
	entries, err := m.reg.Blacklist(ctx)
	if err != nil {
		return entry, err
	}
	return entry, m.applyBlacklist(ctx, entries, entry)
}

func (m *Manager) ReloadBlacklist(ctx context.Context) error {
	if m == nil || m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	ctx = m.effective(ctx)
	entries, err := m.reg.Blacklist(ctx)
	if err != nil {
		return err
	}
	return m.applyBlacklist(ctx, entries, entries)
}

func (m *Manager) applyBlacklist(ctx context.Context, entries []filter.Entry, changed any) error {
	m.mu.Lock()
	list := m.blacklist
	if list == nil {
		list = filter.New()
		m.blacklist = list
	}
	selected := m.selected
	runtimes := make([]*runtime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		runtimes = append(runtimes, rt)
	}
	m.mu.Unlock()
	for _, entry := range list.Entries() {
		if _, err := list.Remove(entry.Kind, entry.Value); err != nil {
			return err
		}
	}
	for _, entry := range entries {
		if _, err := list.Add(entry.Kind, entry.Value); err != nil {
			return err
		}
	}
	for _, rt := range runtimes {
		if rt.service == nil {
			continue
		}
		rt.service.SetBlacklist(list)
		if err := rt.service.Reload(ctx); err != nil {
			return err
		}
	}
	m.notify("blacklist.changed", changed)
	m.notifyMailChanged(selected)
	return nil
}

func (m *Manager) EnqueueSync(key FolderKey) error {
	if m == nil {
		return fmt.Errorf("nil manager")
	}
	resolved, err := m.Resolve(key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return fmt.Errorf("manager is closed")
	}
	if m.queued[resolved] {
		return nil
	}
	select {
	case m.queue <- resolved:
		m.queued[resolved] = true
		return nil
	default:
		return fmt.Errorf("sync queue is full")
	}
}

func (m *Manager) EnqueueAll() error {
	if m == nil || m.reg == nil {
		return fmt.Errorf("registry is nil")
	}
	folders, err := m.reg.ListFolders(m.ctx, "", true)
	if err != nil {
		return err
	}
	m.mu.RLock()
	selected := m.selected
	m.mu.RUnlock()
	keys := make([]FolderKey, 0, len(folders))
	foundSelected := false
	for _, folder := range folders {
		key := FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}
		if key == selected {
			foundSelected = true
			continue
		}
		keys = append(keys, key)
	}
	if foundSelected {
		keys = append([]FolderKey{selected}, keys...)
	}
	var firstErr error
	for _, key := range keys {
		if err := m.EnqueueSync(key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Manager) StartSyncWorkers(count int) {
	if m == nil {
		return
	}
	if count < 1 {
		count = 1
	}
	m.workers.Do(func() {
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return
		}
		for i := 0; i < count; i++ {
			m.wg.Add(1)
			go m.syncWorker()
		}
	})
}

func (m *Manager) syncWorker() {
	defer m.wg.Done()
	for {
		select {
		case key := <-m.queue:
			m.mu.Lock()
			delete(m.queued, key)
			closed := m.closed
			m.mu.Unlock()
			if closed {
				return
			}
			ctx, cancel := context.WithTimeout(m.ctx, syncTimeout)
			_, err := m.Refresh(ctx, key)
			cancel()
			if err != nil {
				continue
			}
		case <-m.ctx.Done():
			return
		}
	}
}

func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	var closeErr error
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.notifier = nil
		m.mu.Unlock()
		m.cancel()
		done := make(chan struct{})
		go func() {
			m.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(closeWait):
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, rt := range m.runtimes {
			if rt != nil && rt.source != nil {
				closeErr = errors.Join(closeErr, rt.source.Close())
				rt.source = nil
			}
		}
		for _, st := range m.stores {
			closeErr = errors.Join(closeErr, st.Close())
		}
		m.closeResourcesLocked()
	})
	return closeErr
}

func (m *Manager) closeResourcesLocked() {
	for _, rt := range m.runtimes {
		if rt != nil && rt.source != nil {
			_ = rt.source.Close()
			rt.source = nil
		}
	}
	for _, st := range m.stores {
		_ = st.Close()
	}
	m.accounts = nil
	m.accountByID = make(map[string]registry.Account)
	m.accountErrs = make(map[string]string)
	m.stores = make(map[string]*store.Store)
	m.folders = make(map[FolderKey]registry.Folder)
	m.runtimes = make(map[FolderKey]*runtime)
	m.selected = FolderKey{}
	for key := range m.queued {
		delete(m.queued, key)
	}
}

func (m *Manager) runtimeFor(key FolderKey) (*runtime, error) {
	resolved, err := m.Resolve(key)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	rt := m.runtimes[resolved]
	m.mu.RUnlock()
	if rt == nil {
		return nil, fmt.Errorf("folder %s/%s is not sync-enabled", resolved.AccountID, resolved.Mailbox)
	}
	rt.mu.Lock()
	errText := rt.err
	if errText == "" && rt.lastError != "" && rt.service == nil {
		errText = rt.lastError
	}
	service := rt.service
	rt.mu.Unlock()
	if errText != "" && service == nil {
		return nil, fmt.Errorf("folder %s/%s: %s", resolved.AccountID, resolved.Mailbox, errText)
	}
	if service == nil {
		return nil, fmt.Errorf("folder %s/%s is unavailable", resolved.AccountID, resolved.Mailbox)
	}
	return rt, nil
}

func (m *Manager) folderStatus(folder registry.Folder, selected FolderKey) FolderStatus {
	key := FolderKey{AccountID: folder.AccountID, Mailbox: folder.Name}
	status := FolderStatus{
		FolderKey:    key,
		Delimiter:    folder.Delimiter,
		Attributes:   append([]string(nil), folder.Attributes...),
		Selected:     key == selected,
		SyncEnabled:  folder.SyncEnabled,
		LastSyncedAt: folder.LastSyncedAt,
		Error:        folder.LastError,
	}
	m.mu.RLock()
	if account, ok := m.accountByID[folder.AccountID]; ok {
		status.AccountName = account.Name
	}
	rt := m.runtimes[key]
	m.mu.RUnlock()
	if rt == nil {
		return status
	}
	rt.mu.Lock()
	status.Syncing = rt.syncing
	status.Loading = rt.loading
	if rt.lastError != "" {
		status.Error = rt.lastError
	}
	if rt.lastSyncedAt > 0 {
		status.LastSyncedAt = rt.lastSyncedAt
	}
	service := rt.service
	staticErr := rt.err
	rt.mu.Unlock()
	if status.Error == "" {
		status.Error = staticErr
	}
	if service != nil {
		status.Stats = service.Stats()
	}
	return status
}

func (m *Manager) emitFolderStatus(rt *runtime) {
	m.mu.RLock()
	selected := m.selected
	m.mu.RUnlock()
	m.notify("mail.folder.status", m.folderStatus(rt.folder, selected))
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

func (m *Manager) notify(event string, props any) {
	if m == nil {
		return
	}
	m.mu.RLock()
	fn := m.notifier
	m.mu.RUnlock()
	if fn != nil {
		fn(event, props)
	}
}

func (m *Manager) effective(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	if m != nil && m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func initialSelection(accounts []registry.Account, folders map[FolderKey]registry.Folder) FolderKey {
	if len(accounts) == 0 {
		return FolderKey{}
	}
	first := accounts[0]
	for _, name := range []string{first.DefaultMailbox, "INBOX"} {
		if name == "" {
			continue
		}
		key := FolderKey{AccountID: first.ID, Mailbox: name}
		if folder, ok := folders[key]; ok && folder.Selectable {
			return key
		}
	}
	names := make([]string, 0)
	for key, folder := range folders {
		if key.AccountID == first.ID && folder.Selectable {
			names = append(names, key.Mailbox)
		}
	}
	if len(names) > 0 {
		sort.Strings(names)
		return FolderKey{AccountID: first.ID, Mailbox: names[0]}
	}
	return FolderKey{AccountID: first.ID, Mailbox: first.DefaultMailbox}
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
