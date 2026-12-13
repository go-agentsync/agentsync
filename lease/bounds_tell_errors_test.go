package lease

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The two error returns of Tell that touch the disk must each report THEIR
// OWN failure: a guard removed would fall through to the next step, which also
// fails, and only the error's operation says which step was refused.
func TestTellNamesTheStepThatFailed(t *testing.T) {
	// The store directory is a regular file: MkdirAll must refuse, as "mkdir".
	root := t.TempDir()
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Store{Dir: blocker, Now: at(noon)}.Tell("o/r", "me", "hello")
	if err == nil || !strings.Contains(err.Error(), "mkdir") {
		t.Fatalf("a store directory that is a file: want a mkdir refusal, got %v", err)
	}

	// The inbox name is a directory: the open must refuse, as "open", and the
	// directory must be left with nothing written in it.
	s := Store{Dir: filepath.Join(root, "store"), Now: at(noon)}
	if err := os.MkdirAll(s.messagesPath("o/r"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = s.Tell("o/r", "me", "hello")
	if err == nil || !strings.Contains(err.Error(), "open") {
		t.Fatalf("an inbox that is a directory: want an open refusal, got %v", err)
	}
	ents, rerr := os.ReadDir(s.messagesPath("o/r"))
	if rerr != nil || len(ents) != 0 {
		t.Errorf("the refused tell left %v (%v) inside the inbox directory", ents, rerr)
	}
}
