package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ⛔ mem-add --index <elsewhere> exited 0 and the NEXT mem-verify refused to read
// the store. The writer is bounded by the reader's rule now, before it writes.
func TestMemAddRefusesAnIndexOutsideThisMemoryDirectory(t *testing.T) {
	dir, _ := memEnv(t)
	other := filepath.Join(t.TempDir(), "MEMORY.md")
	if err := os.WriteFile(other, []byte("# Memory index\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeMem(t, dir, "m.md", "# m\n")
	err := memAdd([]string{"--index", other, "m", "- [m](m.md): d"})
	if err == nil || !strings.Contains(err.Error(), "not this directory's memory index") {
		t.Fatalf("mem-add --index elsewhere = %v; want a refusal", err)
	}
	if got := indexText(t, other); strings.Contains(got, "m.md") {
		t.Errorf("the foreign index was written: %q", got)
	}
}

// ⛔ One poisoned record returned from mem-verify before any other was checked,
// and made saveRecords unreachable. It is skipped and reported; the others are
// still verified, and the command still fails.
func TestMemVerifySkipsAPoisonedRecordAndChecksTheRest(t *testing.T) {
	dir, index := memEnv(t)
	writeMem(t, dir, "good.md", "# good\n")
	if err := memAdd([]string{"good", "- [good](good.md): d"}); err != nil {
		t.Fatal(err)
	}
	rs, err := loadRecords()
	if err != nil {
		t.Fatal(err)
	}
	poisoned := append([]record{{Name: "bad\x1b[2J", Line: "x", Index: filepath.Join(t.TempDir(), "X.md")}}, rs...)
	if err := saveRecords(poisoned); err != nil {
		t.Fatal(err)
	}
	var verr error
	out := captureStdout(t, func() { verr = memVerify(nil) })
	if verr == nil || !strings.Contains(verr.Error(), "refused") {
		t.Errorf("mem-verify = %v; want a refusal error", verr)
	}
	if !strings.Contains(out, "ok       good") {
		t.Errorf("the good record behind the poisoned one was not checked:\n%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("a record name was printed raw:\n%q", out)
	}
	_ = index
}

// orphans prints names another session chose.
func TestOrphansEscapesTheNamesItPrints(t *testing.T) {
	dir, _ := memEnv(t)
	writeMem(t, dir, "lost\x1b[2J.md", "x\n")
	out := captureStdout(t, func() { _ = orphans(nil) })
	if strings.Contains(out, "\x1b") || !strings.Contains(out, `\u001b`) {
		t.Errorf("orphans printed a name raw: %q", out)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, _ = b.ReadFrom(r)
		done <- b.String()
	}()
	func() {
		defer func() { os.Stdout = old }()
		fn()
	}()
	w.Close()
	return <-done
}
