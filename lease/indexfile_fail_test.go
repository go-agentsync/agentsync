package lease

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Each step after the refusals can fail, and when it does the index is the
// bytes it was and no staged file is left beside it.
func TestAnIndexWriteThatFailsAfterStagingLeavesTheIndexAndNoLitter(t *testing.T) {
	boom := errors.New("declined")
	for name, arm := range map[string]func(t *testing.T){
		"stage": func(t *testing.T) {
			saved := createTemp
			createTemp = func(string, string) (*os.File, error) { return nil, boom }
			t.Cleanup(func() { createTemp = saved })
		},
		"chmod": func(t *testing.T) {
			saved := indexChmod
			indexChmod = func(string, os.FileMode) error { return boom }
			t.Cleanup(func() { indexChmod = saved })
		},
		"rename": func(t *testing.T) {
			saved := indexRename
			indexRename = func(string, string) error { return boom }
			t.Cleanup(func() { indexRename = saved })
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "MEMORY.md")
			if err := os.WriteFile(p, []byte("old\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			arm(t)
			if err := WriteIndexFile(p, []byte("new\n")); !errors.Is(err, boom) {
				t.Fatalf("WriteIndexFile = %v, want the failure", err)
			}
			if b, _ := os.ReadFile(p); string(b) != "old\n" {
				t.Errorf("the index is %q after a failed write, want it untouched", b)
			}
			es, err := os.ReadDir(dir)
			if err != nil || len(es) != 1 {
				t.Errorf("%d entries (%v) beside the index after a failed write, want only the index", len(es), err)
			}
		})
	}
}

// beginTake never hands back a nil unlock beside its error, so a caller that
// forgot to check the error fails an assertion rather than crashing.
func TestBeginTakeGivesACallableUnlockBesideItsError(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.Mkdir(s.takesPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	unlock, err := s.beginTake()
	if err == nil || unlock == nil {
		t.Fatalf("beginTake = %v, %v, want an error and a callable unlock", unlock != nil, err)
	}
	unlock()
}

// A line whose "text" is a string but which is not JSON is dropped, and counted.
func TestAMessageLineThatIsTornAfterItsTextIsCountedAsDropped(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.WriteFile(s.messagesPath("o/r"), []byte(`{"text":"x"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, dropped, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 0 || dropped != 1 {
		t.Fatalf("%d live, %d dropped, %v, want 0 live and 1 dropped", len(live), dropped, err)
	}
}
