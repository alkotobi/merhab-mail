package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAttachmentPersistenceAndCleanup(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.UpsertHeader(ctx, CachedMessage{
		Mailbox: "INBOX", UIDValidity: 1, UID: 7,
		From: "a@example.test", To: "me@example.test", Subject: "report",
		Date: time.Unix(1, 0),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAttachment(ctx, Attachment{
		Mailbox: "INBOX", UIDValidity: 1, UID: 7,
		ID: "2", Filename: "report.pdf", ContentType: "application/pdf",
		Size: 3, Data: []byte("pdf"),
	}); err != nil {
		t.Fatal(err)
	}

	items, err := st.ListAttachments(ctx, "INBOX", 1, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Filename != "report.pdf" || items[0].ID != "2" {
		t.Fatalf("attachments = %#v", items)
	}
	got, err := st.GetAttachment(ctx, "INBOX", 1, 7, "2")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data) != "pdf" {
		t.Fatalf("data = %q", string(got.Data))
	}

	if err := st.DeleteUIDs(ctx, "INBOX", 1, []uint32{7}); err != nil {
		t.Fatal(err)
	}
	items, err = st.ListAttachments(ctx, "INBOX", 1, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("attachments after delete = %#v", items)
	}
}

func TestAttachmentFlagSurvivesHeaderUpsert(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	m := CachedMessage{
		Mailbox: "INBOX", UIDValidity: 1, UID: 9,
		From: "a@example.test", To: "me@example.test", Subject: "report",
		Date: time.Unix(1, 0), HasAttachments: true, AttachmentsCaptured: true,
	}
	if err := st.UpsertHeader(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.Subject = "updated"
	if err := st.UpsertHeader(ctx, m); err != nil {
		t.Fatal(err)
	}
	cached, err := st.Cached(ctx, "INBOX", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 1 || !cached[0].HasAttachments || !cached[0].AttachmentsCaptured {
		t.Fatalf("cached = %#v", cached)
	}
}
