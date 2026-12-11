package mail

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/registry"
	"merhabmail/internal/secret"
)

type managerSource struct {
	*fakeSource
	mailbox string
	factory *managerFactory
}

func (s *managerSource) Mailbox() string { return s.mailbox }

func (s *managerSource) SelectMailbox(_ context.Context, name string) error {
	s.mailbox = name
	s.factory.mu.Lock()
	headers, ok := s.factory.headers[name]
	fail := s.factory.fail[name]
	s.factory.mu.Unlock()
	if fail != nil {
		return fail
	}
	if ok {
		s.fakeSource.headers = headers
	} else {
		s.fakeSource.headers = nil
	}
	return nil
}

type managerFactory struct {
	mu             sync.Mutex
	boxes          []imapclient.Mailbox
	headers        map[string][]imapclient.Header
	fail           map[string]error
	opened         map[string]int
	createdFolders []string
	sources        []*fakeSource
}

func newManagerFactory() *managerFactory {
	return &managerFactory{
		headers: make(map[string][]imapclient.Header),
		fail:    make(map[string]error),
		opened:  make(map[string]int),
	}
}

func (f *managerFactory) source(_ context.Context, _ registry.Account, mailbox string) (imapclient.Source, error) {
	f.mu.Lock()
	f.opened[mailbox]++
	fail := f.fail[mailbox]
	f.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	base := newFakeSource()
	base.mailboxes = append([]imapclient.Mailbox(nil), f.boxes...)
	base.createdFolders = &f.createdFolders
	if headers, ok := f.headers[mailbox]; ok {
		base.headers = headers
	}
	f.sources = append(f.sources, base)
	return &managerSource{fakeSource: base, mailbox: mailbox, factory: f}, nil
}

func managerHeaders(prefix string) []imapclient.Header {
	return []imapclient.Header{
		{UID: 3, From: "boss@example.com", FromName: "Boss", Subject: prefix + " report", Date: time.Unix(100, 0)},
		{UID: 2, From: "friend@example.org", FromName: "Friend", Subject: prefix + " note", Date: time.Unix(90, 0)},
		{UID: 1, From: "team@example.org", FromName: "Team", Subject: prefix + " hello", Date: time.Unix(80, 0)},
	}
}

func newManagerRegistry(t *testing.T) *registry.DB {
	t.Helper()
	t.Setenv(secret.PasswordEnv, "test-password")
	reg, err := registry.Open(filepath.Join(t.TempDir(), "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	return reg
}

func addManagerAccount(t *testing.T, reg *registry.DB, id, name string) registry.Account {
	t.Helper()
	account := registry.Account{
		ID:             id,
		Name:           name,
		Host:           "imap.example.test",
		Port:           993,
		User:           id + "@example.test",
		Security:       "tls",
		DefaultMailbox: "INBOX",
		KeyringAccount: id + "@example.test",
		DBPath:         filepath.Join(filepath.Dir(reg.Path()), "accounts", id+".db"),
		Limit:          10,
		PreviewBytes:   64,
		Enabled:        true,
	}
	saved, err := reg.UpsertAccount(context.Background(), account)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func newTestManager(t *testing.T, reg *registry.DB, factory *managerFactory) *Manager {
	t.Helper()
	m := NewManager(context.Background(), reg, filter.New(), factory.source, 10, 64)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func setupManager(t *testing.T) (*Manager, *registry.DB, registry.Account, *managerFactory) {
	t.Helper()
	reg := newManagerRegistry(t)
	account := addManagerAccount(t, reg, "alpha", "Alpha")
	factory := newManagerFactory()
	factory.boxes = []imapclient.Mailbox{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{"\\Marked"}},
		{Name: "Archive", Delimiter: "/", Attributes: []string{"\\Archive"}},
	}
	factory.headers["INBOX"] = managerHeaders("inbox")
	factory.headers["Archive"] = managerHeaders("archive")
	m := newTestManager(t, reg, factory)
	if err := m.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return m, reg, account, factory
}

type managerEvent struct {
	event string
	props any
}

func recordManagerEvents(m *Manager) *[]managerEvent {
	events := &[]managerEvent{}
	var mu sync.Mutex
	m.SetNotifier(func(event string, props any) {
		mu.Lock()
		*events = append(*events, managerEvent{event: event, props: props})
		mu.Unlock()
	})
	return events
}

func TestManagerReusesAccountSourceAcrossFolders(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := setupManager(t)
	if _, err := m.Refresh(ctx, FolderKey{Mailbox: "INBOX"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(ctx, FolderKey{Mailbox: "Archive"}); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	sources := len(factory.sources)
	factory.mu.Unlock()
	if sources != 1 {
		t.Fatalf("opened %d sources, want 1 shared account source", sources)
	}
}

func TestManagerCreateFolder(t *testing.T) {
	ctx := context.Background()
	m, reg, account, factory := setupManager(t)

	status, err := m.CreateFolder(ctx, account.ID, "  Projects  ")
	if err != nil {
		t.Fatal(err)
	}
	if status.AccountID != account.ID || status.Mailbox != "Projects" {
		t.Fatalf("status = %+v", status)
	}
	if len(factory.createdFolders) != 1 || factory.createdFolders[0] != "Projects" {
		t.Fatalf("created folders = %v", factory.createdFolders)
	}
	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, folder := range folders {
		if folder.AccountID == account.ID && folder.Mailbox == "Projects" {
			found = true
		}
	}
	if !found {
		t.Fatalf("new folder missing from manager: %+v", folders)
	}
	if _, err := reg.GetFolder(ctx, account.ID, "Projects"); err != nil {
		t.Fatalf("new folder missing from registry: %v", err)
	}
	if _, err := m.CreateFolder(ctx, account.ID, "  "); err == nil {
		t.Fatal("expected empty folder name error")
	}
}

func TestManagerLoadCreatesFoldersAndSelectsINBOX(t *testing.T) {
	m, reg, account, _ := setupManager(t)
	ctx := context.Background()

	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("folder count = %d, want 2", len(folders))
	}
	if folders[0].Mailbox != "Archive" || folders[1].Mailbox != "INBOX" {
		t.Fatalf("folders not sorted: %+v", folders)
	}
	if !folders[1].Selected || folders[0].Selected {
		t.Fatalf("selected flags = %v/%v", folders[0].Selected, folders[1].Selected)
	}
	if !folders[1].SyncEnabled || folders[1].AccountName != "Alpha" {
		t.Fatalf("unexpected INBOX status: %+v", folders[1])
	}

	status := m.Status()
	if status.Mailbox != "INBOX" || status.AccountID != account.ID {
		t.Fatalf("status = %+v", status)
	}
	if status.CentralDBPath != reg.Path() || status.AccountDBPath != account.DBPath {
		t.Fatalf("status paths = %+v", status)
	}
	if status.ConfigDir != filepath.Dir(filepath.Dir(account.DBPath)) {
		t.Fatalf("config dir = %q", status.ConfigDir)
	}
	if !status.PasswordReady {
		t.Fatal("password not reported ready")
	}

	accounts, err := m.Accounts(ctx)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts = %+v, err = %v", accounts, err)
	}
}

func TestManagerResolveAndRouteToFolders(t *testing.T) {
	m, _, account, _ := setupManager(t)
	ctx := context.Background()
	if _, err := m.Refresh(ctx, FolderKey{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(ctx, FolderKey{Mailbox: "Archive"}); err != nil {
		t.Fatal(err)
	}

	selected, err := m.Resolve(FolderKey{})
	if err != nil || selected != (FolderKey{AccountID: account.ID, Mailbox: "INBOX"}) {
		t.Fatalf("resolved empty key = %+v, err = %v", selected, err)
	}
	archive, err := m.Resolve(FolderKey{Mailbox: "Archive"})
	if err != nil || archive.Mailbox != "Archive" {
		t.Fatalf("resolved archive key = %+v, err = %v", archive, err)
	}
	if _, err := m.Resolve(FolderKey{Mailbox: "Missing"}); err == nil {
		t.Fatal("expected error for unknown folder")
	}
	if _, err := m.Resolve(FolderKey{AccountID: account.ID, Mailbox: "Missing"}); err == nil {
		t.Fatal("expected error for unknown mailbox")
	}

	inbox, err := m.List(ctx, FolderKey{})
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 3 || !strings.HasPrefix(inbox[0].Subject, "inbox") {
		t.Fatalf("unexpected inbox messages: %+v", inbox)
	}
	archived, err := m.List(ctx, FolderKey{AccountID: account.ID, Mailbox: "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 3 || !strings.HasPrefix(archived[0].Subject, "archive") {
		t.Fatalf("unexpected archive messages: %+v", archived)
	}
	detail, err := m.Show(ctx, FolderKey{Mailbox: "Archive"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if detail.UID != 3 || !strings.HasPrefix(detail.Subject, "archive") {
		t.Fatalf("unexpected detail: %+v", detail.Message)
	}
	found, err := m.Search(ctx, FolderKey{Mailbox: "Archive"}, "note")
	if err != nil || len(found) != 1 || found[0].Subject != "archive note" {
		t.Fatalf("unexpected search result: %+v, err = %v", found, err)
	}
	stats, err := m.Stats(ctx, FolderKey{})
	if err != nil || stats.Important != 3 {
		t.Fatalf("unexpected stats: %+v, err = %v", stats, err)
	}
}

func TestManagerRefreshUpdatesSyncStateAndEvents(t *testing.T) {
	m, reg, account, _ := setupManager(t)
	events := recordManagerEvents(m)
	ctx := context.Background()

	messages, err := m.Refresh(ctx, FolderKey{})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	folder, err := reg.GetFolder(ctx, account.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if folder.LastSyncedAt <= 0 || folder.UIDCount != 3 || folder.UIDValidity != 1 {
		t.Fatalf("folder sync state = %+v", folder)
	}
	if folder.FetchedCount != 3 {
		t.Fatalf("folder fetched count = %d, want 3", folder.FetchedCount)
	}
	if folder.LastError != "" {
		t.Fatalf("folder last error = %q", folder.LastError)
	}

	snapshot := *events
	statusCount := 0
	var firstStatus, lastStatus FolderStatus
	var changedProps map[string]any
	errorCount := 0
	for _, event := range snapshot {
		switch event.event {
		case "mail.folder.status":
			status, ok := event.props.(FolderStatus)
			if !ok {
				t.Fatalf("folder status props = %T", event.props)
			}
			if statusCount == 0 {
				firstStatus = status
			}
			lastStatus = status
			statusCount++
		case "mail.changed":
			props, ok := event.props.(map[string]any)
			if !ok {
				t.Fatalf("mail.changed props = %T", event.props)
			}
			changedProps = props
		case "mail.error":
			errorCount++
		}
	}
	if statusCount < 2 {
		t.Fatalf("folder status events = %d", statusCount)
	}
	if !firstStatus.Syncing || lastStatus.Syncing {
		t.Fatalf("syncing flags = %v/%v", firstStatus.Syncing, lastStatus.Syncing)
	}
	if lastStatus.RemoteCount != 3 || lastStatus.FetchedCount != 3 || !lastStatus.Complete {
		t.Fatalf("folder counts = remote %d fetched %d complete %v", lastStatus.RemoteCount, lastStatus.FetchedCount, lastStatus.Complete)
	}
	if changedProps == nil {
		t.Fatal("missing mail.changed event")
	}
	keys := make([]string, 0, len(changedProps))
	for key := range changedProps {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "account_id,count,mailbox,stats" {
		t.Fatalf("mail.changed keys = %v", keys)
	}
	if changedProps["account_id"] != account.ID || changedProps["mailbox"] != "INBOX" || changedProps["count"] != 3 {
		t.Fatalf("mail.changed props = %+v", changedProps)
	}
	if _, ok := changedProps["stats"].(Stats); !ok {
		t.Fatalf("mail.changed stats = %T", changedProps["stats"])
	}
	if errorCount != 0 {
		t.Fatalf("unexpected error events = %d", errorCount)
	}
}

func TestManagerFetchAllPersistsCompleteState(t *testing.T) {
	m, reg, account, _ := setupManager(t)
	ctx := context.Background()
	if err := m.FetchAll(ctx, FolderKey{}); err != nil {
		t.Fatal(err)
	}
	folder, err := reg.GetFolder(ctx, account.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if folder.LastSyncedAt <= 0 || folder.UIDCount != 3 || folder.FetchedCount != 3 || folder.LastError != "" {
		t.Fatalf("folder sync state = %+v", folder)
	}
	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range folders {
		if status.Mailbox == "INBOX" && !status.Complete {
			t.Fatalf("inbox not complete: %+v", status)
		}
	}
}

func TestManagerBlacklistAddReloadsAllRuntimes(t *testing.T) {
	m, reg, _, _ := setupManager(t)
	ctx := context.Background()
	events := recordManagerEvents(m)
	if _, err := m.Refresh(ctx, FolderKey{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(ctx, FolderKey{Mailbox: "Archive"}); err != nil {
		t.Fatal(err)
	}

	entry, err := m.AddBlacklist(ctx, "sender", "boss@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Value != "boss@example.com" {
		t.Fatalf("entry = %+v", entry)
	}
	for _, key := range []FolderKey{{}, {Mailbox: "Archive"}} {
		messages, err := m.List(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range messages {
			if message.From == "boss@example.com" {
				t.Fatalf("%s still has blacklisted message", key.Mailbox)
			}
		}
	}
	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		if folder.Stats.Blocked != 1 || folder.Stats.Blacklist["sender"] != 1 {
			t.Fatalf("folder %s stats = %+v", folder.Mailbox, folder.Stats)
		}
	}
	entries, err := reg.Blacklist(ctx)
	if err != nil || len(entries) != 1 {
		t.Fatalf("registry blacklist = %+v, err = %v", entries, err)
	}

	changed := 0
	mailChanged := 0
	for _, event := range *events {
		switch event.event {
		case "blacklist.changed":
			changed++
		case "mail.changed":
			mailChanged++
		}
	}
	if changed != 1 || mailChanged < 1 {
		t.Fatalf("events: blacklist.changed=%d mail.changed=%d", changed, mailChanged)
	}
}

func TestManagerLoadDefersSourceErrors(t *testing.T) {
	reg := newManagerRegistry(t)
	addManagerAccount(t, reg, "alpha", "Alpha")
	factory := newManagerFactory()
	factory.boxes = []imapclient.Mailbox{
		{Name: "INBOX", Delimiter: "/"},
		{Name: "Archive", Delimiter: "/"},
	}
	factory.headers["INBOX"] = managerHeaders("inbox")
	factory.headers["Archive"] = managerHeaders("archive")
	factory.fail["Archive"] = errors.New("dial failed")
	m := newTestManager(t, reg, factory)
	if err := m.Load(context.Background()); err != nil {
		t.Fatal(err)
	}

	folders, err := m.Folders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		if folder.Error != "" {
			t.Fatalf("unexpected %s load error = %q", folder.Mailbox, folder.Error)
		}
	}
	if _, err := m.Refresh(context.Background(), FolderKey{Mailbox: "Archive"}); err == nil || !strings.Contains(err.Error(), "dial failed") {
		t.Fatalf("archive refresh error = %v", err)
	}
	if messages, err := m.List(context.Background(), FolderKey{}); err != nil || len(messages) != 0 {
		t.Fatalf("inbox list = %d, err = %v", len(messages), err)
	}
}

func TestEnsureSourceReopensDeadConnection(t *testing.T) {
	ctx := context.Background()
	reg := newManagerRegistry(t)
	account := addManagerAccount(t, reg, "alpha", "Alpha")
	factory := newManagerFactory()
	factory.boxes = []imapclient.Mailbox{{Name: "INBOX", Delimiter: "/"}}
	m := newTestManager(t, reg, factory)
	if err := m.QuickLoad(ctx); err != nil {
		t.Fatal(err)
	}
	rt, err := m.runtimeFor(FolderKey{AccountID: account.ID, Mailbox: "INBOX"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ensureSource(ctx, rt); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	first := factory.sources[len(factory.sources)-1]
	factory.mu.Unlock()
	first.closed = true
	if err := m.ensureSource(ctx, rt); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	count := len(factory.sources)
	factory.mu.Unlock()
	if count != 2 {
		t.Fatalf("opened %d IMAP sources, want 2", count)
	}
}

func TestRefreshClearsStoredFolderError(t *testing.T) {
	ctx := context.Background()
	reg := newManagerRegistry(t)
	account := addManagerAccount(t, reg, "alpha", "Alpha")
	if err := reg.SetFolderSyncState(ctx, account.ID, "INBOX", registry.FolderSyncState{
		UIDValidity: 1,
		UIDCount:    3,
		LastError:   "old error",
	}); err != nil {
		t.Fatal(err)
	}
	factory := newManagerFactory()
	factory.boxes = []imapclient.Mailbox{{Name: "INBOX", Delimiter: "/"}}
	factory.headers["INBOX"] = managerHeaders("inbox")
	m := newTestManager(t, reg, factory)
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(ctx, FolderKey{AccountID: account.ID, Mailbox: "INBOX"}); err != nil {
		t.Fatal(err)
	}
	folder, err := reg.GetFolder(ctx, account.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if folder.LastError != "" {
		t.Fatalf("stored error = %q", folder.LastError)
	}
	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range folders {
		if item.Mailbox == "INBOX" && item.Error != "" {
			t.Fatalf("folder error = %q", item.Error)
		}
	}
}

func TestQuickLoadDefersIMAP(t *testing.T) {
	ctx := context.Background()
	reg := newManagerRegistry(t)
	_ = addManagerAccount(t, reg, "alpha", "Alpha")
	factory := newManagerFactory()
	factory.boxes = []imapclient.Mailbox{
		{Name: "INBOX", Delimiter: "/"},
		{Name: "Archive", Delimiter: "/", Attributes: []string{"\\Archive"}},
	}
	m := newTestManager(t, reg, factory)
	if err := m.QuickLoad(ctx); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	opened := len(factory.opened)
	factory.mu.Unlock()
	if opened != 0 {
		t.Fatalf("QuickLoad opened %d IMAP sources", opened)
	}
	folders, err := m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 1 || folders[0].Mailbox != "INBOX" {
		t.Fatalf("unexpected cached folders %#v", folders)
	}
	if messages, err := m.List(ctx, FolderKey{}); err != nil || len(messages) != 0 {
		t.Fatalf("cached list = %d, err = %v", len(messages), err)
	}
	if err := m.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	factory.mu.Lock()
	opened = len(factory.opened)
	factory.mu.Unlock()
	if opened != 1 {
		t.Fatalf("Discover opened %d IMAP sources, want 1", opened)
	}
	folders, err = m.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("discovered folders = %d, want 2", len(folders))
	}
}
