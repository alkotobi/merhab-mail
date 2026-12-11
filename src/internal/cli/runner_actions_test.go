package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUIDs(t *testing.T) {
	uids, err := parseUIDs("1,2; 3\n4")
	if err != nil {
		t.Fatal(err)
	}
	if len(uids) != 4 || uids[0] != 1 || uids[3] != 4 {
		t.Fatalf("uids = %v", uids)
	}
	if _, err := parseUIDs("1,x"); err == nil {
		t.Fatal("expected invalid uid error")
	}
}

func TestSplitAddresses(t *testing.T) {
	got := splitAddresses("a@example.test, b@example.test;\nc@example.test")
	if len(got) != 3 || got[0] != "a@example.test" || got[2] != "c@example.test" {
		t.Fatalf("addresses = %v", got)
	}
}

func TestDraftFromBodyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(path, []byte("hello agent"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{}
	draft, err := r.draftFromOptions(options{
		to:       "a@example.test,b@example.test",
		cc:       "c@example.test",
		subject:  "subject",
		bodyFile: path,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.To) != 2 || len(draft.Cc) != 1 || draft.Subject != "subject" || draft.Body != "hello agent" {
		t.Fatalf("draft = %+v", draft)
	}
}

func TestDraftFromAttachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("attached bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{}
	draft, err := r.draftFromOptions(options{
		to:          "a@example.test",
		attachments: stringList{path},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(draft.Attachments))
	}
	if draft.Attachments[0].Filename != "note.txt" || string(draft.Attachments[0].Data) != "attached bytes" {
		t.Fatalf("attachment = %+v", draft.Attachments[0])
	}
}

func TestUsageCoversAgentActions(t *testing.T) {
	usage := Usage()
	for _, command := range []string{"read-many", "archive-many", "delete-many", "move-many", "compose", "send", "reply-send", "attachment-download", "folder-create", "fetch-all", "select"} {
		if !strings.Contains(usage, command) {
			t.Fatalf("usage missing %q", command)
		}
	}
	if !strings.Contains(usage, "--attachment PATH") {
		t.Fatal("usage missing --attachment PATH")
	}
	if !strings.Contains(usage, "--remote") {
		t.Fatal("usage missing --remote")
	}
}
