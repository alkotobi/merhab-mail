package mail

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

func TestFetchAllCachesAllBodiesAndAttachments(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	src.headers = make([]imapclient.Header, 0, 5)
	for uid := uint32(1); uid <= 5; uid++ {
		src.headers = append(src.headers, imapclient.Header{
			UID: uid, From: "friend@example.org", Subject: "hello", Date: time.Unix(int64(uid), 0),
		})
	}
	src.raw = []byte("MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"mix\"\r\n" +
		"\r\n" +
		"--mix\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"Hello\r\n" +
		"--mix\r\n" +
		"Content-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename=\"report.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		"cGRm\r\n" +
		"--mix--\r\n")
	st := newTestStore(t)
	s := New(src, st, filter.New(), 2, 0)
	var completeTotal int
	err := s.FetchAll(ctx, func(done, total int, phase string) {
		if phase == "complete" {
			completeTotal = total
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if completeTotal != 5 {
		t.Fatalf("complete total = %d, want 5", completeTotal)
	}
	cached, err := st.Cached(ctx, "INBOX", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 5 {
		t.Fatalf("cached = %d, want 5", len(cached))
	}
	messages, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 5 {
		t.Fatalf("listed messages = %d, want 5", len(messages))
	}
	for _, m := range cached {
		if !m.HasBody || !m.HasAttachments || !m.AttachmentsCaptured {
			t.Fatalf("message %d flags = body:%t attachment:%t captured:%t", m.UID, m.HasBody, m.HasAttachments, m.AttachmentsCaptured)
		}
	}
	attachments, err := st.ListAttachments(ctx, "INBOX", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(attachments) != 1 || string(attachments[0].Filename) != "report.pdf" {
		t.Fatalf("attachments = %#v", attachments)
	}
	if len(src.bodies) != 5 {
		t.Fatalf("bodies fetched = %d, want 5", len(src.bodies))
	}
}

func TestFetchAllSkipsBlacklistedBodies(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	blacklist := filter.New()
	if _, err := blacklist.Add(filter.KindSender, "spam@example.net"); err != nil {
		t.Fatal(err)
	}
	s := New(src, newTestStore(t), blacklist, 10, 0)
	if err := s.FetchAll(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := src.bodies[2]; ok {
		t.Fatal("fetched body for blacklisted uid")
	}
	if src.junkCalls[2] != 1 {
		t.Fatalf("junk moves for uid 2 = %d, want 1", src.junkCalls[2])
	}
}

func TestSaveAttachmentUsesSafeFilename(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MERHAB_MAIL_DOWNLOAD_DIR", dir)
	path, err := SaveAttachment(store.Attachment{Filename: "../report.pdf", Data: []byte("pdf")})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("path = %q, dir = %q", path, dir)
	}
	if strings.Contains(filepath.Base(path), "/") || filepath.Base(path) == ".." {
		t.Fatalf("unsafe filename: %q", filepath.Base(path))
	}
}
