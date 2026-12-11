package mail

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/store"
)

type fakeSource struct {
	mailbox           string
	mailboxes         []imapclient.Mailbox
	headers           []imapclient.Header
	raw               []byte
	previewed         map[uint32]int
	bodies            map[uint32]int
	seenCalls         map[uint32]int
	unseenCalls       map[uint32]int
	archiveCalls      map[uint32]int
	junkCalls         map[uint32]int
	moveCalls         map[string]int
	batchRead         map[string]int
	batchArchive      int
	batchMove         map[string]int
	batchDelete       int
	appendCalls       int
	lastSent          []byte
	deleteCalls       map[uint32]int
	uidCalls          int
	headersSinceCalls int
	createdFolders    *[]string
	closed            bool
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		mailboxes: []imapclient.Mailbox{
			{Name: "Archive", Delimiter: "/", Attributes: []string{"\\Archive"}},
			{Name: "INBOX", Delimiter: "/", Attributes: []string{"\\Marked"}},
			{Name: "Projects/Work", Delimiter: "/", Attributes: []string{}},
			{Name: "Group", Delimiter: "/", Attributes: []string{"\\Noselect"}},
		},
		headers: []imapclient.Header{
			{UID: 3, From: "boss@example.com", Subject: "Quarterly report", Date: time.Unix(100, 0)},
			{UID: 2, From: "spam@example.net", Subject: "Buy now", Date: time.Unix(90, 0)},
			{UID: 1, From: "friend@example.org", Subject: "Lunch", Date: time.Unix(80, 0)},
		},
		previewed:    make(map[uint32]int),
		bodies:       make(map[uint32]int),
		seenCalls:    make(map[uint32]int),
		unseenCalls:  make(map[uint32]int),
		archiveCalls: make(map[uint32]int),
		junkCalls:    make(map[uint32]int),
		moveCalls:    make(map[string]int),
		batchRead:    make(map[string]int),
		batchMove:    make(map[string]int),
		deleteCalls:  make(map[uint32]int),
	}
}

func (f *fakeSource) Mailbox() string {
	if f.mailbox != "" {
		return f.mailbox
	}
	return "INBOX"
}

func (f *fakeSource) SelectMailbox(_ context.Context, name string) error {
	f.mailbox = name
	return nil
}

func (f *fakeSource) SyncStatus(context.Context) (imapclient.SyncStatus, error) {
	var next uint32 = 1
	for _, h := range f.headers {
		if h.UID >= next {
			next = h.UID + 1
		}
	}
	return imapclient.SyncStatus{UIDNext: next, UIDValidity: 1, NumMessages: uint32(len(f.headers))}, nil
}

func (f *fakeSource) HeadersSince(ctx context.Context, uid uint32) ([]imapclient.Header, error) {
	f.headersSinceCalls++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]imapclient.Header, 0, len(f.headers))
	for _, h := range f.headers {
		if h.UID >= uid {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeSource) FlagsChangedSince(context.Context, uint64) (map[uint32][]string, error) {
	uids, err := f.UIDs(context.Background())
	if err != nil {
		return nil, err
	}
	out := make(map[uint32][]string, len(uids))
	for _, uid := range uids {
		out[uid] = []string{}
	}
	return out, nil
}

func (f *fakeSource) Bodies(ctx context.Context, uids []uint32) (map[uint32][]byte, error) {
	out := make(map[uint32][]byte, len(uids))
	for _, uid := range uids {
		body, err := f.BodyFull(ctx, uid)
		if err != nil {
			return nil, err
		}
		out[uid] = body
	}
	return out, nil
}

func (f *fakeSource) UIDValidity(context.Context) (uint32, error) { return 1, nil }

func (f *fakeSource) UIDs(ctx context.Context) ([]uint32, error) {
	return f.SearchUIDs(ctx, imapclient.SearchQuery{})
}

func (f *fakeSource) SearchUIDs(ctx context.Context, q imapclient.SearchQuery) ([]uint32, error) {
	f.uidCalls++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	contains := func(hay, needle string) bool {
		needle = strings.TrimSpace(strings.ToLower(needle))
		if needle == "" {
			return true
		}
		return strings.Contains(strings.ToLower(hay), needle)
	}
	out := make([]uint32, 0, len(f.headers))
	for _, h := range f.headers {
		if !contains(h.From+" "+h.FromName, q.From) {
			continue
		}
		if !contains(h.To, q.To) {
			continue
		}
		if !contains(h.Subject, q.Subject) {
			continue
		}
		if q.Text != "" {
			hay := strings.ToLower(h.From + " " + h.FromName + " " + h.To + " " + h.Subject)
			if !strings.Contains(hay, strings.ToLower(q.Text)) {
				continue
			}
		}
		if !q.Since.IsZero() && h.Date.Before(q.Since) {
			continue
		}
		if !q.Before.IsZero() && !h.Date.Before(q.Before) {
			continue
		}
		out = append(out, h.UID)
	}
	return out, nil
}

func (f *fakeSource) List(ctx context.Context, limit int) ([]imapclient.Header, error) {
	uids, err := f.UIDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(uids) > limit {
		uids = uids[:limit]
	}
	return f.Headers(ctx, uids)
}

func (f *fakeSource) Headers(ctx context.Context, uids []uint32) ([]imapclient.Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	want := map[uint32]bool{}
	for _, uid := range uids {
		want[uid] = true
	}
	out := make([]imapclient.Header, 0)
	for _, h := range f.headers {
		if want[h.UID] {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeSource) Flags(ctx context.Context, uids []uint32) (map[uint32][]string, error) {
	headers, err := f.Headers(ctx, uids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint32][]string, len(headers))
	for _, h := range headers {
		out[h.UID] = append([]string(nil), h.Flags...)
	}
	return out, nil
}

func (f *fakeSource) Preview(ctx context.Context, uid uint32, size int) (string, error) {
	f.previewed[uid]++
	return "preview of " + string(rune('0'+uid)), nil
}

func (f *fakeSource) Body(ctx context.Context, uid uint32) ([]byte, error) {
	f.bodies[uid]++
	return f.bodyBytes()
}

func (f *fakeSource) BodyFull(ctx context.Context, uid uint32) ([]byte, error) {
	f.bodies[uid]++
	return f.bodyBytes()
}

func (f *fakeSource) bodyBytes() ([]byte, error) {
	if len(f.raw) > 0 {
		return f.raw, nil
	}
	return []byte("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhello body"), nil
}

func (f *fakeSource) AttachmentInfo(ctx context.Context, uids []uint32) (map[uint32]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		out[uid] = false
	}
	return out, nil
}

func (f *fakeSource) MarkSeen(ctx context.Context, uid uint32) error {
	f.seenCalls[uid]++
	return ctx.Err()
}

func (f *fakeSource) MarkUnseen(ctx context.Context, uid uint32) error {
	f.unseenCalls[uid]++
	return ctx.Err()
}

func (f *fakeSource) SetRead(ctx context.Context, uids []uint32, read bool) error {
	f.batchRead[fmt.Sprintf("%v:%v", uids, read)]++
	return ctx.Err()
}

func (f *fakeSource) Archive(ctx context.Context, uid uint32) error {
	f.archiveCalls[uid]++
	return ctx.Err()
}

func (f *fakeSource) ArchiveMany(ctx context.Context, uids []uint32) error {
	f.batchArchive++
	return ctx.Err()
}

func (f *fakeSource) MoveToJunk(ctx context.Context, uid uint32) error {
	f.junkCalls[uid]++
	return ctx.Err()
}

func (f *fakeSource) Move(ctx context.Context, uid uint32, mailbox string) error {
	f.moveCalls[fmt.Sprintf("%d:%s", uid, mailbox)]++
	return ctx.Err()
}

func (f *fakeSource) MoveMany(ctx context.Context, uids []uint32, mailbox string) error {
	f.batchMove[fmt.Sprintf("%v:%s", uids, mailbox)]++
	return ctx.Err()
}

func (f *fakeSource) AppendSent(ctx context.Context, raw []byte) error {
	f.appendCalls++
	f.lastSent = append([]byte(nil), raw...)
	return ctx.Err()
}

func (f *fakeSource) Delete(ctx context.Context, uid uint32) error {
	f.deleteCalls[uid]++
	return ctx.Err()
}

func (f *fakeSource) DeleteMany(ctx context.Context, uids []uint32) error {
	f.batchDelete++
	return ctx.Err()
}

func (f *fakeSource) Mailboxes(context.Context) ([]imapclient.Mailbox, error) {
	return f.mailboxes, nil
}

func (f *fakeSource) CreateMailbox(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("mailbox name is empty")
	}
	if f.createdFolders != nil {
		*f.createdFolders = append(*f.createdFolders, name)
	}
	for _, box := range f.mailboxes {
		if box.Name == name {
			return ctx.Err()
		}
	}
	f.mailboxes = append(f.mailboxes, imapclient.Mailbox{Name: name, Delimiter: "/", Attributes: []string{}})
	return ctx.Err()
}

func (f *fakeSource) Ping(ctx context.Context) error {
	if f.closed {
		return fmt.Errorf("use of closed connection")
	}
	return ctx.Err()
}

func (f *fakeSource) Alive() bool { return !f.closed }

func (f *fakeSource) Close() error {
	f.closed = true
	return nil
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestRefreshSkipsBlacklistedBeforePreview(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	blacklist := filter.New()
	if _, err := blacklist.Add(filter.KindSender, "spam@example.net"); err != nil {
		t.Fatal(err)
	}
	s := New(src, newTestStore(t), blacklist, 10, 64)
	messages, err := s.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	if _, ok := src.previewed[2]; ok {
		t.Fatal("preview fetched for blacklisted uid")
	}
	if got := s.Stats().Blocked; got != 1 {
		t.Fatalf("blocked = %d, want 1", got)
	}
	if got := src.junkCalls[2]; got != 1 {
		t.Fatalf("junk moves for uid 2 = %d, want 1", got)
	}
}

func TestJunkShowsBlacklistedMessages(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	src.mailbox = "Junk"
	blacklist := filter.New()
	if _, err := blacklist.Add(filter.KindSender, "spam@example.net"); err != nil {
		t.Fatal(err)
	}
	s := New(src, newTestStore(t), blacklist, 10, 64)
	s.SetIdentity("Junk", 1)
	messages, err := s.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("junk messages = %d, want 3", len(messages))
	}
	if got := s.Stats().Important; got != 3 {
		t.Fatalf("important = %d, want 3", got)
	}
	if _, err := s.Show(ctx, 2); err != nil {
		t.Fatalf("show blacklisted junk message: %v", err)
	}
	if err := s.SetRead(ctx, []uint32{2}, true); err != nil {
		t.Fatalf("mark blacklisted junk message read: %v", err)
	}
}

func TestListUsesCacheWithoutIMAP(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before := src.uidCalls
	if _, err := s.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(ctx); err != nil {
		t.Fatal(err)
	}
	if src.uidCalls != before {
		t.Fatalf("List hit IMAP %d times", src.uidCalls-before)
	}
}

func TestRemoteListBypassesCache(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 0)
	messages, err := s.RemoteList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	if messages[0].UID != 3 || messages[0].Subject != "Quarterly report" {
		t.Fatalf("first message = %+v", messages[0])
	}
}

func TestRemoteMoreWidensServerWindow(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 1, 0)
	first, err := s.RemoteList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("initial remote messages = %d, want 1", len(first))
	}
	expanded, err := s.RemoteMore(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(expanded) != 3 {
		t.Fatalf("expanded remote messages = %d, want 3", len(expanded))
	}
}

func TestRemoteShowBypassesCache(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	src.raw = []byte("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\ncached body")
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Show(ctx, 3); err != nil {
		t.Fatal(err)
	}
	src.raw = []byte("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nserver body")
	detail, err := s.RemoteShow(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Body, "server body") {
		t.Fatalf("remote body = %q", detail.Body)
	}
	if strings.Contains(detail.Body, "cached body") {
		t.Fatalf("remote show used cached body = %q", detail.Body)
	}
}

func TestMoreExpandsLimit(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 1, 0)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.Stats(); got.Limit != 1 || got.Fetched != 1 || !got.HasMore {
		t.Fatalf("initial stats = %+v", got)
	}
	messages, err := s.More(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	if got := s.Stats(); got.Limit != 2 || got.Fetched != 2 || !got.HasMore {
		t.Fatalf("expanded stats = %+v", got)
	}
}

func TestMoreCachedUsesLocalRowsWithoutIMAP(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 2, 0)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before := src.uidCalls
	messages, stats, err := s.MoreCached(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if src.uidCalls != before {
		t.Fatalf("MoreCached hit IMAP %d times", src.uidCalls-before)
	}
	if len(messages) != 2 || stats.Limit != 3 {
		t.Fatalf("messages = %d, stats = %+v", len(messages), stats)
	}
}

func TestRefreshCleansCachedPreview(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	junk := "ーーーーーー=_Part_674521_123\nContent-Type: text/plain; charset=\"utf-8\"\n\nYour monthly statement has arrived"
	if err := st.UpsertHeader(ctx, store.CachedMessage{
		Mailbox:     "INBOX",
		UIDValidity: 1,
		UID:         3,
		From:        "boss@example.com",
		Subject:     "Quarterly report",
		Date:        time.Unix(100, 0),
		Preview:     junk,
	}); err != nil {
		t.Fatal(err)
	}
	src := newFakeSource()
	s := New(src, st, filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	cached, err := st.Cached(ctx, "INBOX", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cached {
		if m.UID == 3 && m.Preview != "Your monthly statement has arrived" {
			t.Fatalf("cached preview = %q", m.Preview)
		}
	}
	if src.previewed[3] != 0 {
		t.Fatalf("unnecessary preview fetch = %d", src.previewed[3])
	}
}

func TestShowRejectsBlacklisted(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	blacklist := filter.New()
	if _, err := blacklist.Add(filter.KindSender, "spam@example.net"); err != nil {
		t.Fatal(err)
	}
	s := New(src, newTestStore(t), blacklist, 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Show(ctx, 2); err == nil {
		t.Fatal("expected error for blacklisted uid")
	}
	if len(src.bodies) != 0 {
		t.Fatal("body fetched for blacklisted uid")
	}
	detail, err := s.Show(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Body, "hello body") {
		t.Fatalf("unexpected body %q", detail.Body)
	}
	if detail.Format != "html" || !strings.Contains(detail.HTML, "hello body") {
		t.Fatalf("unexpected html %q format %q", detail.HTML, detail.Format)
	}
	if src.seenCalls[1] != 1 {
		t.Fatalf("remote mark-seen calls = %d", src.seenCalls[1])
	}
	visible, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range visible {
		if m.UID == 1 && !m.Seen {
			t.Fatal("message not marked seen locally")
		}
	}
	if err := s.MarkUnread(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if src.unseenCalls[1] != 1 {
		t.Fatalf("remote mark-unseen calls = %d", src.unseenCalls[1])
	}
	visible, err = s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range visible {
		if m.UID == 1 && m.Seen {
			t.Fatal("message not marked unread locally")
		}
	}
}

func TestArchiveRemovesLocalAndCallsRemote(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	st := newTestStore(t)
	s := New(src, st, filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if src.archiveCalls[3] != 1 {
		t.Fatalf("remote archive calls = %d", src.archiveCalls[3])
	}
	cached, err := st.Cached(ctx, "INBOX", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cached {
		if m.UID == 3 {
			t.Fatal("archived message still cached locally")
		}
	}
	visible, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range visible {
		if m.UID == 3 {
			t.Fatal("archived message still visible")
		}
	}
}

func TestMailboxesFiltersUnselectableFolders(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	s := New(newFakeSource(), st, filter.New(), 10, 64)
	boxes, err := s.Mailboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(boxes) != 3 {
		t.Fatalf("mailbox count = %d, want 3", len(boxes))
	}
	for _, box := range boxes {
		if box.Name == "Group" {
			t.Fatal("unselectable mailbox returned")
		}
	}
}

func TestDeleteRemovesLocalAndCallsRemote(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	st := newTestStore(t)
	s := New(src, st, filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMessage(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if src.deleteCalls[3] != 1 {
		t.Fatalf("remote delete calls = %d", src.deleteCalls[3])
	}
	cached, err := st.Cached(ctx, "INBOX", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cached {
		if m.UID == 3 {
			t.Fatal("deleted message still cached locally")
		}
	}
}

func TestAddBlacklistHidesAndKeepsBody(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	st := newTestStore(t)
	s := New(src, st, filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Show(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddBlacklist(ctx, "sender", "boss@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Show(ctx, 3); err == nil {
		t.Fatal("newly blacklisted uid still visible")
	}
	body, ok, err := st.Body(ctx, "INBOX", 1, 3)
	if err != nil || !ok || !strings.Contains(body, "hello body") {
		t.Fatalf("cached body missing: ok=%v body=%q err=%v", ok, body, err)
	}
	list, err := st.LoadBlacklist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !list.Blocked("boss@example.com", "anything") {
		t.Fatal("blacklist not persisted")
	}
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.Search(ctx, "lunch")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UID != 1 {
		t.Fatalf("unexpected search result %+v", got)
	}
}

func TestMove(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Move(ctx, 1, "Projects/Work"); err != nil {
		t.Fatal(err)
	}
	if src.moveCalls["1:Projects/Work"] != 1 {
		t.Fatalf("move calls = %v", src.moveCalls)
	}
	got, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range got {
		if m.UID == 1 {
			t.Fatal("moved message still listed")
		}
	}
}

func TestAppendSent(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if err := s.AppendSent(ctx, []byte("Subject: saved\r\n\r\nbody")); err != nil {
		t.Fatal(err)
	}
	if src.appendCalls != 1 || !strings.Contains(string(src.lastSent), "Subject: saved") {
		t.Fatalf("append calls = %d raw = %q", src.appendCalls, src.lastSent)
	}
}

func TestComposeReplyAndReplyAll(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	src.raw = []byte("From: \"Friend\" <friend@example.org>\r\n" +
		"Reply-To: reply@example.org\r\n" +
		"To: me@example.test, other@example.test\r\n" +
		"Cc: cc@example.test\r\n" +
		"Subject: Lunch plans\r\n" +
		"Message-ID: <abc@example.org>\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\nhello body")
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	reply, err := s.Compose(ctx, DraftReply, "me@example.test", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.To) != 1 || !strings.Contains(reply.To[0], "reply@example.org") {
		t.Fatalf("reply recipients = %v", reply.To)
	}
	if reply.Subject != "Re: Lunch plans" || !strings.Contains(reply.Body, "hello body") {
		t.Fatalf("unexpected reply %+v", reply)
	}
	all, err := s.Compose(ctx, DraftReplyAll, "me@example.test", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.To) != 2 || len(all.Cc) != 1 {
		t.Fatalf("reply-all recipients = %v cc=%v", all.To, all.Cc)
	}
	if all.InReplyTo != "<abc@example.org>" {
		t.Fatalf("in-reply-to = %q", all.InReplyTo)
	}
}

func TestRefreshUsesIncrementalSearchAfterFullSync(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 0)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	uidCalls := src.uidCalls
	src.headers = append(src.headers, imapclient.Header{UID: 4, From: "new@example.com", Subject: "new", Date: time.Unix(110, 0)})
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if src.uidCalls != uidCalls {
		t.Fatalf("incremental refresh ran full UID search (%d extra)", src.uidCalls-uidCalls)
	}
	if src.headersSinceCalls != 1 {
		t.Fatalf("HeadersSince calls = %d, want 1", src.headersSinceCalls)
	}
}
