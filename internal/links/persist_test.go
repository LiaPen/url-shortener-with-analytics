package links

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The requirement: codes created before a restart still resolve after it.
// "Restart" here is closing the store and opening a new one on the same file.
func TestLinksAndVisitsSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.jsonl")

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Create("https://go.dev", "keep")
	s.Create("https://example.org", "gone")
	s.Resolve("keep")
	s.Resolve("keep")
	s.Delete("gone")
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	target, err := s.Resolve("keep")
	if err != nil || target != "https://go.dev" {
		t.Fatalf("after restart Resolve(keep) = %q, %v", target, err)
	}
	l, _ := s.Get("keep")
	if l.Visits != 3 || l.LastVisitAt == nil {
		t.Errorf("visits after restart and one more redirect = %d, want 3", l.Visits)
	}
	if _, err := s.Get("gone"); err != ErrNotFound {
		t.Errorf("deleted link came back after restart: %v", err)
	}
	// ids continue after the highest one seen, they do not restart at 1
	n, _ := s.Create("https://new.example", "next")
	if n.ID != 3 {
		t.Errorf("first id after restart = %d, want 3", n.ID)
	}
}

func TestResetEmptiesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.jsonl")
	s, _ := Open(path)
	s.Create("https://go.dev", "aaaa")
	if err := s.Reset(); err != nil {
		t.Fatal(err)
	}
	s.Create("https://go.dev", "bbbb")
	s.Close()

	s, _ = Open(path)
	defer s.Close()
	all := s.List()
	if len(all) != 1 || all[0].Code != "bbbb" || all[0].ID != 1 {
		t.Errorf("after reset and restart: %+v, want only bbbb with id 1", all)
	}
}

// A crash in the middle of a write leaves a half line at the end. The store
// must still start, with everything before it.
func TestTornLastLineIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.jsonl")
	s, _ := Open(path)
	s.Create("https://go.dev", "safe")
	s.Close()

	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"op":"create","id":2,"co`)
	f.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("torn last line should be tolerated: %v", err)
	}
	defer s.Close()
	if _, err := s.Get("safe"); err != nil {
		t.Errorf("link before the torn line was lost: %v", err)
	}
}

func TestDamageInTheMiddleIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.jsonl")
	content := strings.Join([]string{
		`{"op":"create","id":1,"code":"aaaa","url":"https://a.example","at":"2026-11-26T10:00:00Z"}`,
		`not json`,
		`{"op":"create","id":2,"code":"bbbb","url":"https://b.example","at":"2026-11-26T10:00:01Z"}`,
	}, "\n") + "\n"
	os.WriteFile(path, []byte(content), 0o644)

	if s, err := Open(path); err == nil {
		s.Close()
		t.Error("a bad line in the middle of the file should stop the start-up")
	}
}

func TestOpenCreatesDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "links.jsonl")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("data file was not created: %v", err)
	}
}
