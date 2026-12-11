package registry

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRegistryPersistsAccountsFoldersAndBlacklist(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "registry.db")
	reg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := reg.UpsertAccount(ctx, Account{
		ID:             "first",
		Name:           "First",
		Host:           "imap.example.test",
		Port:           993,
		User:           "first@example.test",
		Security:       "tls",
		DefaultMailbox: "INBOX",
		DBPath:         filepath.Join(t.TempDir(), "first.db"),
		Limit:          20,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpsertAccount(ctx, Account{
		ID:             "second",
		Name:           "Second",
		Host:           "imap.example.test",
		Port:           993,
		User:           "second@example.test",
		Security:       "tls",
		DefaultMailbox: "INBOX",
		DBPath:         filepath.Join(t.TempDir(), "second.db"),
		Limit:          20,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.UpsertFolders(ctx, first.ID, []MailboxInfo{
		{Name: "INBOX", Delimiter: "/"},
		{Name: "Archive", Delimiter: "/", Attributes: []string{"\\Archive"}},
		{Name: "Group", Delimiter: "/", Attributes: []string{"\\Noselect"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetFolderSyncState(ctx, first.ID, "INBOX", FolderSyncState{
		UIDValidity:  7,
		UIDCount:     11,
		FetchedCount: 9,
		LastSyncedAt: 123,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddBlacklist(ctx, "domain", "spam.test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Close(); err != nil {
		t.Fatal(err)
	}

	reg, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reg.Close() }()
	accounts, err := reg.ListAccounts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 || accounts[0].ID != "first" || accounts[1].ID != "second" {
		t.Fatalf("unexpected accounts %#v", accounts)
	}
	folders, err := reg.ListFolders(ctx, first.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 {
		t.Fatalf("unexpected sync folders %#v", folders)
	}
	inbox, err := reg.GetFolder(ctx, first.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if inbox.UIDValidity != 7 || inbox.UIDCount != 11 || inbox.FetchedCount != 9 || inbox.LastSyncedAt != 123 {
		t.Fatalf("unexpected folder state %#v", inbox)
	}
	group, err := reg.GetFolder(ctx, first.ID, "Group")
	if err != nil {
		t.Fatal(err)
	}
	if group.Selectable || group.SyncEnabled {
		t.Fatalf("noselect folder is selectable %#v", group)
	}
	entries, err := reg.Blacklist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || string(entries[0].Kind) != "domain" || entries[0].Value != "spam.test" {
		t.Fatalf("unexpected blacklist %#v", entries)
	}
}

func TestRegistryPersistsSMTPSettings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "registry.db")
	reg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpsertAccount(ctx, Account{
		ID:             "smtp",
		Name:           "smtp",
		Host:           "imap.example.test",
		Port:           993,
		User:           "me@example.test",
		Security:       "tls",
		SMTPHost:       "smtp.example.test",
		SMTPPort:       465,
		SMTPSecurity:   "tls",
		SMTPUser:       "smtp-user@example.test",
		DefaultMailbox: "INBOX",
		DBPath:         filepath.Join(t.TempDir(), "smtp.db"),
		Limit:          10,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Close(); err != nil {
		t.Fatal(err)
	}
	reg, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reg.Close() }()
	account, err := reg.GetAccount(ctx, "smtp")
	if err != nil {
		t.Fatal(err)
	}
	if account.SMTPHost != "smtp.example.test" || account.SMTPPort != 465 || account.SMTPSecurity != "tls" || account.SMTPUser != "smtp-user@example.test" {
		t.Fatalf("unexpected smtp settings %#v", account)
	}
}

func TestAccountIdentityAndPaths(t *testing.T) {
	id := AccountID("Merhab@Example.test", "IMAP.Example.test")
	if id == "" {
		t.Fatal("empty account id")
	}
	again := AccountID("merhab@example.test", "imap.example.test")
	if id != again {
		t.Fatalf("account id is not stable: %q != %q", id, again)
	}
	path := AccountDBPath("/tmp/merhab-mail/accounts", id)
	if want := "/tmp/merhab-mail/accounts/" + id + ".db"; path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}
