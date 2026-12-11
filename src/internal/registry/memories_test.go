package registry

import (
	"context"
	"path/filepath"
	"testing"
)

func openTestRegistry(t *testing.T) *DB {
	t.Helper()
	reg, err := Open(filepath.Join(t.TempDir(), "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	return reg
}

func TestMemoryConflictRequiresResolution(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	first, err := reg.AddMemory(ctx, Memory{
		Scope: MemoryScopeGeneral, Topic: "tone", Text: "Use a formal tone",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !first.Saved {
		t.Fatal("expected first memory to save")
	}

	second, err := reg.AddMemory(ctx, Memory{
		Scope: MemoryScopeFolder, AccountID: "acct", Folder: "INBOX", Topic: "tone", Text: "Use a casual tone",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if second.Saved {
		t.Fatal("expected conflicting memory to block")
	}
	if len(second.Conflicts) != 1 || second.Conflicts[0].Text != "Use a formal tone" {
		t.Fatalf("conflicts = %#v", second.Conflicts)
	}
}

func TestMemorySpecificWinsKeepsGeneralForOtherFolders(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	if _, err := reg.AddMemory(ctx, Memory{Scope: MemoryScopeGeneral, Topic: "tone", Text: "Use a formal tone"}, ""); err != nil {
		t.Fatal(err)
	}
	resolved, err := reg.AddMemory(ctx, Memory{
		Scope: MemoryScopeFolder, AccountID: "acct", Folder: "INBOX", Topic: "tone", Text: "Use a casual tone",
	}, "specific-wins")
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.Saved {
		t.Fatalf("expected specific-wins to save, got %#v", resolved)
	}

	inbox, err := reg.EffectiveMemories(ctx, "acct", "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 1 || inbox[0].Text != "Use a casual tone" {
		t.Fatalf("INBOX memories = %#v", inbox)
	}

	other, err := reg.EffectiveMemories(ctx, "acct", "Sent")
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 1 || other[0].Text != "Use a formal tone" {
		t.Fatalf("Sent memories = %#v", other)
	}
}

func TestMemoryDuplicateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	m := Memory{Scope: MemoryScopeGeneral, Topic: "signature", Text: "Sign as Merhab"}
	if _, err := reg.AddMemory(ctx, m, ""); err != nil {
		t.Fatal(err)
	}
	again, err := reg.AddMemory(ctx, m, "")
	if err != nil {
		t.Fatal(err)
	}
	if !again.Saved || again.Resolution != "duplicate" {
		t.Fatalf("duplicate = %#v", again)
	}
	all, err := reg.Memories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("expected 1 memory, got %d", len(all))
	}
}

func TestMemoryRemove(t *testing.T) {
	ctx := context.Background()
	reg := openTestRegistry(t)

	saved, err := reg.AddMemory(ctx, Memory{Scope: MemoryScopeGeneral, Text: "Keep replies short"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.RemoveMemory(ctx, saved.Memory.ID); err != nil {
		t.Fatal(err)
	}
	all, err := reg.Memories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("expected no memories, got %d", len(all))
	}
}
