package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"merhabmail/internal/agent"
	"merhabmail/internal/filter"
	"merhabmail/internal/imapclient"
	"merhabmail/internal/mail"
	"merhabmail/internal/registry"
)

type fakeSender struct {
	ch chan outgoing
}

func (f *fakeSender) Send(event, payload string) {
	f.ch <- outgoing{event: event, payload: payload}
}

type fakeSource struct{}

func (fakeSource) Mailbox() string                             { return "INBOX" }
func (fakeSource) SelectMailbox(context.Context, string) error { return nil }
func (fakeSource) SyncStatus(context.Context) (imapclient.SyncStatus, error) {
	return imapclient.SyncStatus{UIDNext: 2, UIDValidity: 1, NumMessages: 1}, nil
}
func (fakeSource) HeadersSince(context.Context, uint32) ([]imapclient.Header, error) {
	return fakeSource{}.Headers(context.Background(), []uint32{1})
}
func (fakeSource) FlagsChangedSince(context.Context, uint64) (map[uint32][]string, error) {
	return fakeSource{}.Flags(context.Background(), []uint32{1})
}
func (fakeSource) Bodies(ctx context.Context, uids []uint32) (map[uint32][]byte, error) {
	out := make(map[uint32][]byte, len(uids))
	for _, uid := range uids {
		body, err := fakeSource{}.BodyFull(ctx, uid)
		if err != nil {
			return nil, err
		}
		out[uid] = body
	}
	return out, nil
}
func (fakeSource) UIDValidity(context.Context) (uint32, error) { return 1, nil }
func (fakeSource) UIDs(context.Context) ([]uint32, error)      { return []uint32{1}, nil }
func (fakeSource) SearchUIDs(context.Context, imapclient.SearchQuery) ([]uint32, error) {
	return []uint32{1}, nil
}
func (fakeSource) List(ctx context.Context, limit int) ([]imapclient.Header, error) {
	uids, err := fakeSource{}.UIDs(ctx)
	if err != nil {
		return nil, err
	}
	return fakeSource{}.Headers(ctx, uids)
}
func (fakeSource) Headers(context.Context, []uint32) ([]imapclient.Header, error) {
	return []imapclient.Header{{UID: 1, From: "a@example.test", Subject: "hello"}}, nil
}
func (fakeSource) Flags(context.Context, []uint32) (map[uint32][]string, error) {
	return map[uint32][]string{1: {}}, nil
}
func (fakeSource) Preview(context.Context, uint32, int) (string, error) { return "preview", nil }
func (fakeSource) Body(context.Context, uint32) ([]byte, error) {
	return []byte("From: a@example.test\r\nTo: me@example.test\r\nSubject: hello\r\n" +
		"Message-ID: <1@example.test>\r\nContent-Type: text/plain\r\n\r\nbody"), nil
}
func (fakeSource) BodyFull(ctx context.Context, uid uint32) ([]byte, error) {
	return fakeSource{}.Body(ctx, uid)
}
func (fakeSource) AttachmentInfo(ctx context.Context, uids []uint32) (map[uint32]bool, error) {
	out := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		out[uid] = false
	}
	return out, ctx.Err()
}
func (fakeSource) MarkSeen(context.Context, uint32) error        { return nil }
func (fakeSource) MarkUnseen(context.Context, uint32) error      { return nil }
func (fakeSource) SetRead(context.Context, []uint32, bool) error { return nil }
func (fakeSource) Mailboxes(context.Context) ([]imapclient.Mailbox, error) {
	return []imapclient.Mailbox{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{}},
		{Name: "Archive", Delimiter: "/", Attributes: []string{"\\Archive"}},
	}, nil
}
func (fakeSource) CreateMailbox(context.Context, string) error      { return nil }
func (fakeSource) Ping(ctx context.Context) error                   { return ctx.Err() }
func (fakeSource) Alive() bool                                      { return true }
func (fakeSource) Archive(context.Context, uint32) error            { return nil }
func (fakeSource) ArchiveMany(context.Context, []uint32) error      { return nil }
func (fakeSource) MoveToJunk(context.Context, uint32) error         { return nil }
func (fakeSource) Move(context.Context, uint32, string) error       { return nil }
func (fakeSource) MoveMany(context.Context, []uint32, string) error { return nil }
func (fakeSource) AppendSent(context.Context, []byte) error         { return nil }
func (fakeSource) Delete(context.Context, uint32) error             { return nil }
func (fakeSource) DeleteMany(context.Context, []uint32) error       { return nil }
func (fakeSource) Close() error                                     { return nil }

func newTestManager(t *testing.T) (*mail.Manager, func()) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	reg, err := registry.Open(filepath.Join(dir, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.UpsertAccount(ctx, registry.Account{
		ID:             "test",
		Name:           "test",
		Host:           "imap.example.test",
		Port:           993,
		User:           "a@example.test",
		Security:       "tls",
		DefaultMailbox: "INBOX",
		KeyringAccount: "a@example.test",
		DBPath:         filepath.Join(dir, "account.db"),
		Limit:          10,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.UpsertFolders(ctx, "test", []registry.MailboxInfo{
		{Name: "INBOX", Delimiter: "/"},
		{Name: "Archive", Delimiter: "/"},
	}); err != nil {
		t.Fatal(err)
	}
	factory := func(context.Context, registry.Account, string) (imapclient.Source, error) {
		return fakeSource{}, nil
	}
	mgr := mail.NewManager(ctx, reg, filter.New(), factory, 10, 0)
	if err := mgr.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Refresh(ctx, mail.FolderKey{}); err != nil {
		t.Fatal(err)
	}
	return mgr, func() {
		_ = mgr.Close()
		_ = reg.Close()
	}
}

func TestRPCList(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 32)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	b.Handle("rpc", `{"id":"1","method":"mail.list","params":{}}`)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-sender.ch:
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if !resp.OK || resp.ID != "1" {
				t.Fatalf("unexpected response %+v", resp)
			}
			items, ok := resp.Result.([]any)
			if !ok || len(items) != 1 {
				t.Fatalf("unexpected result %#v", resp.Result)
			}
			return
		case <-deadline:
			t.Fatal("timeout waiting for rpc response")
		}
	}
}

func TestRPCBatchActions(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 64)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	requests := []string{
		`{"id":"read","method":"mail.read","params":{"account_id":"test","mailbox":"INBOX","uids":[1],"read":true}}`,
		`{"id":"delete","method":"mail.delete_many","params":{"account_id":"test","mailbox":"INBOX","uids":[1]}}`,
		`{"id":"archive","method":"mail.archive_many","params":{"account_id":"test","mailbox":"INBOX","uids":[1]}}`,
		`{"id":"move","method":"mail.move_many","params":{"account_id":"test","mailbox":"INBOX","uids":[1],"target":"Archive"}}`,
	}
	for _, request := range requests {
		b.Handle("rpc", request)
	}
	want := map[string]bool{"read": true, "delete": true, "archive": true, "move": true}
	deadline := time.After(3 * time.Second)
	for len(want) > 0 {
		select {
		case msg := <-sender.ch:
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if !want[resp.ID] {
				continue
			}
			if !resp.OK {
				t.Fatalf("rpc %s failed: %+v", resp.ID, resp.Error)
			}
			result, ok := resp.Result.(map[string]any)
			if !ok || result["count"] != float64(1) {
				t.Fatalf("rpc %s result = %#v", resp.ID, resp.Result)
			}
			delete(want, resp.ID)
		case <-deadline:
			t.Fatalf("timeout waiting for rpc responses: %v", want)
		}
	}
}

func TestRPCCompose(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 32)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	b.Handle("rpc", `{"id":"2","method":"mail.compose","params":{"kind":"reply","uid":1}}`)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-sender.ch:
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if !resp.OK || resp.ID != "2" {
				t.Fatalf("unexpected response %+v", resp)
			}
			draft, ok := resp.Result.(map[string]any)
			if !ok || draft["subject"] != "Re: hello" {
				t.Fatalf("unexpected draft %#v", resp.Result)
			}
			return
		case <-deadline:
			t.Fatal("timeout waiting for rpc response")
		}
	}
}

func TestRPCFetchAllStartsAndEmitsProgress(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 64)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	b.Handle("rpc", `{"id":"fetch","method":"mail.fetch_all","params":{"account_id":"test","mailbox":"INBOX"}}`)

	sawResponse := false
	sawComplete := false
	deadline := time.After(5 * time.Second)
	for !sawComplete {
		select {
		case msg := <-sender.ch:
			if msg.event == "rpc:response" {
				var resp Response
				if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
					t.Fatal(err)
				}
				if resp.ID == "fetch" && resp.OK {
					sawResponse = true
				}
				continue
			}
			if msg.event != "event" {
				continue
			}
			var event Event
			if err := json.Unmarshal([]byte(msg.payload), &event); err != nil {
				t.Fatal(err)
			}
			if event.Type != "mail.fetch_all_progress" {
				continue
			}
			props, ok := event.Properties.(map[string]any)
			if ok && props["complete"] == true {
				sawComplete = true
			}
		case <-deadline:
			t.Fatal("timeout waiting for fetch all progress")
		}
	}
	if !sawResponse {
		t.Fatal("missing immediate started response")
	}
}

func TestRPCMoreReturnsCachedRowsImmediately(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 32)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	b.Handle("rpc", `{"id":"more","method":"mail.more","params":{"account_id":"test","mailbox":"INBOX","count":1}}`)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-sender.ch:
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.ID != "more" || !resp.OK {
				t.Fatalf("unexpected response %+v", resp)
			}
			result, ok := resp.Result.(map[string]any)
			if !ok {
				t.Fatalf("unexpected result %#v", resp.Result)
			}
			items, ok := result["messages"].([]any)
			if !ok || len(items) != 1 {
				t.Fatalf("messages = %#v", result["messages"])
			}
			stats, ok := result["stats"].(map[string]any)
			if !ok {
				t.Fatalf("stats = %#v", result["stats"])
			}
			if limit, ok := stats["limit"].(float64); !ok || limit < 11 {
				t.Fatalf("limit = %#v", stats["limit"])
			}
			return
		case <-deadline:
			t.Fatal("timeout waiting for rpc response")
		}
	}
}

func TestRPCAgentReset(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 8)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)
	b.AttachAgent(agent.New(ctx, "opencode", t.TempDir(), "", func(string, any) {}))

	b.Handle("rpc", `{"id":"agent-reset","method":"agent.reset","params":{}}`)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-sender.ch:
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.ID != "agent-reset" || !resp.OK {
				t.Fatalf("unexpected response %+v", resp)
			}
			result, ok := resp.Result.(map[string]any)
			if !ok || result["reset"] != true {
				t.Fatalf("result = %#v", resp.Result)
			}
			return
		case <-deadline:
			t.Fatal("timeout waiting for rpc response")
		}
	}
}

func TestRPCFolderCreate(t *testing.T) {
	ctx := context.Background()
	sender := &fakeSender{ch: make(chan outgoing, 16)}
	emitter := NewEmitter(sender)
	defer emitter.Close()
	mgr, cleanup := newTestManager(t)
	defer cleanup()
	b := New(ctx, mgr, emitter)

	b.Handle("rpc", `{"id":"folder-create","method":"mail.folder_create","params":{"account_id":"test","name":"Projects"}}`)

	sawResponse := false
	sawFolders := false
	deadline := time.After(3 * time.Second)
	for !sawResponse || !sawFolders {
		select {
		case msg := <-sender.ch:
			if msg.event == "event" {
				var event Event
				if err := json.Unmarshal([]byte(msg.payload), &event); err == nil && event.Type == "mail.folders.changed" {
					sawFolders = true
				}
				continue
			}
			if msg.event != "rpc:response" {
				continue
			}
			var resp Response
			if err := json.Unmarshal([]byte(msg.payload), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.ID != "folder-create" || !resp.OK {
				t.Fatalf("unexpected response %+v", resp)
			}
			result, ok := resp.Result.(map[string]any)
			if !ok || result["mailbox"] != "Projects" || result["account_id"] != "test" {
				t.Fatalf("result = %#v", resp.Result)
			}
			sawResponse = true
		case <-deadline:
			t.Fatalf("timeout response=%v folders=%v", sawResponse, sawFolders)
		}
	}
}
