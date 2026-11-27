package mail

import (
	"context"
	"testing"

	"merhabmail/internal/filter"
)

func TestBatchActions(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource()
	s := New(src, newTestStore(t), filter.New(), 10, 64)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRead(ctx, []uint32{1, 2}, true); err != nil {
		t.Fatal(err)
	}
	if src.batchRead["[1 2]:true"] != 1 {
		t.Fatalf("batch read calls = %v", src.batchRead)
	}
	messages, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range messages {
		if message.UID == 1 || message.UID == 2 {
			if !message.Seen {
				t.Fatalf("message %d was not marked read", message.UID)
			}
		}
	}
	if err := s.DeleteMany(ctx, []uint32{1}); err != nil {
		t.Fatal(err)
	}
	if src.batchDelete != 1 {
		t.Fatalf("batch delete calls = %d", src.batchDelete)
	}
	if err := s.ArchiveMany(ctx, []uint32{2}); err != nil {
		t.Fatal(err)
	}
	if src.batchArchive != 1 {
		t.Fatalf("batch archive calls = %d", src.batchArchive)
	}
	if err := s.MoveMany(ctx, []uint32{3}, "Projects/Work"); err != nil {
		t.Fatal(err)
	}
	if src.batchMove["[3]:Projects/Work"] != 1 {
		t.Fatalf("batch move calls = %v", src.batchMove)
	}
	messages, err = s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 0 {
		t.Fatalf("messages after batch actions = %d", len(messages))
	}
}
