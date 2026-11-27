package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"merhabmail/internal/filter"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestLegacyBlacklistImportDeletesFile(t *testing.T) {
	ctx := context.Background()
	legacy := filepath.Join(t.TempDir(), "blacklist.json")
	list := filter.New()
	if _, err := list.Add(filter.KindDomain, "example.net"); err != nil {
		t.Fatal(err)
	}
	if err := list.Save(legacy); err != nil {
		t.Fatal(err)
	}
	st := openTestStore(t)
	count, imported, err := st.ImportLegacyBlacklist(ctx, legacy)
	if err != nil || !imported || count != 1 {
		t.Fatalf("import = %d, %v, %v", count, imported, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("legacy file not removed")
	}
	again, imported, err := st.ImportLegacyBlacklist(ctx, legacy)
	if err != nil || imported || again != 0 {
		t.Fatalf("second import = %d, %v, %v", again, imported, err)
	}
	loaded, err := st.LoadBlacklist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Blocked("a@example.net", "hello") {
		t.Fatal("legacy rule not loaded")
	}
}

func TestCachedBodyPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mail.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m := CachedMessage{
		Mailbox: "INBOX", UIDValidity: 7, UID: 42,
		From: "a@example.test", Domain: "example.test",
		Subject: "hello", Date: time.Unix(100, 0), Seen: false,
	}
	if err := st.UpsertHeader(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBody(ctx, m.Mailbox, m.UIDValidity, m.UID, "cached body"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	body, ok, err := reopened.Body(ctx, m.Mailbox, m.UIDValidity, m.UID)
	if err != nil || !ok || body != "cached body" {
		t.Fatalf("body = %q, %v, %v", body, ok, err)
	}
}

func TestReclassifyHidesMatchingCachedRows(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	m := CachedMessage{
		Mailbox: "INBOX", UIDValidity: 1, UID: 1,
		From: "spam@example.net", Domain: "example.net",
		Subject: "buy now", Date: time.Unix(100, 0),
	}
	if err := st.UpsertHeader(ctx, m); err != nil {
		t.Fatal(err)
	}
	list := filter.New()
	if _, err := list.Add(filter.KindSender, "spam@example.net"); err != nil {
		t.Fatal(err)
	}
	changed, err := st.Reclassify(ctx, m.Mailbox, m.UIDValidity, list)
	if err != nil || changed != 1 {
		t.Fatalf("reclassify = %d, %v", changed, err)
	}
	cached, err := st.Cached(ctx, m.Mailbox, m.UIDValidity)
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 1 || !cached[0].Hidden {
		t.Fatalf("cached = %+v", cached)
	}
}

func TestDomainOf(t *testing.T) {
	if got := DomainOf("Name <User@Example.NET>"); got != "example.net" {
		t.Fatalf("DomainOf = %q", got)
	}
	if got := DomainOf(strings.TrimSpace("no-at-sign")); got != "" {
		t.Fatalf("DomainOf = %q", got)
	}
}
