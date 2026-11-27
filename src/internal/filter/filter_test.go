package filter

import (
	"path/filepath"
	"testing"
)

func TestBlocked(t *testing.T) {
	l := New()
	_, _ = l.Add(KindSender, "News@Example.com")
	_, _ = l.Add(KindDomain, "spam.net")
	_, _ = l.Add(KindSubject, "limited time")

	cases := []struct {
		from, subject string
		want          bool
	}{
		{"news@example.com", "hello", true},
		{"Alice <NEWS@example.com>", "hello", true},
		{"a@sub.spam.net", "hello", true},
		{"a@spam.net", "hello", true},
		{"a@notspam.net", "hello", false},
		{"boss@example.org", "Limited Time Offer", true},
		{"boss@example.org", "meeting notes", false},
	}
	for _, tc := range cases {
		if got := l.Blocked(tc.from, tc.subject); got != tc.want {
			t.Errorf("Blocked(%q, %q) = %v, want %v", tc.from, tc.subject, got, tc.want)
		}
	}
}

func TestSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blacklist.json")
	l := New()
	if _, err := l.Add(KindSender, "x@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Add(KindDomain, "ads.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Add(KindSubject, "unsubscribe"); err != nil {
		t.Fatal(err)
	}
	if err := l.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(loaded.Entries()); got != 3 {
		t.Fatalf("entries = %d, want 3", got)
	}
	if !loaded.Blocked("o@sub.ads.test", "hello") {
		t.Fatal("domain rule lost after reload")
	}
	if _, err := loaded.Remove(KindSender, "x@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Save(path); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Blocked("x@example.com", "hello") {
		t.Fatal("sender rule persisted after removal")
	}
}

func TestParseKind(t *testing.T) {
	for input, want := range map[string]Kind{
		"from":    KindSender,
		"EMAIL":   KindSender,
		" host ":  KindDomain,
		"subject": KindSubject,
	} {
		got, err := ParseKind(input)
		if err != nil {
			t.Fatalf("ParseKind(%q): %v", input, err)
		}
		if got != want {
			t.Errorf("ParseKind(%q) = %q, want %q", input, got, want)
		}
	}
	if _, err := ParseKind("label"); err == nil {
		t.Fatal("expected error for unknown kind")
	}
}
