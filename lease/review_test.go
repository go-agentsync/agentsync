package lease

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// ⛔ One unreadable stray `.lease` used to refuse EVERY claim, because overlapping
// returned on any ErrUnread without asking fileMayConcern. Control: a file whose
// name may enclose the claim still refuses, so this does not pass by never
// refusing.
func TestAnUnreadableStrayLeaseRefusesOnlyTheClaimsItMayEnclose(t *testing.T) {
	at := time.Unix(100000, 0)
	s := store(t, at)
	if err := os.WriteFile(filepath.Join(s.Dir, "zzz.lease"), bytes.Repeat([]byte(" "), MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		resource string
		refused  bool
	}{
		{"unrelated/thing", false},
		{"o/r", false},
		{"zzz", true},
		{"zzz/x", true},
	} {
		_, err := s.Acquire(c.resource, "carol", "", time.Hour)
		if got := errors.Is(err, ErrUnread); got != c.refused {
			t.Errorf("Acquire(%s) = %v, refused=%v, want refused=%v", c.resource, err, got, c.refused)
		}
	}
}

// The owner comes from another session's file: Held.Error must escape it.
func TestHeldErrorEscapesTheOwner(t *testing.T) {
	e := &Held{By: Lease{Owner: "evil\x1b[2J\u202e", Expires: time.Unix(1000, 0)}}
	msg := e.Error()
	if strings.ContainsAny(msg, "\x1b\u202e") || !strings.Contains(msg, `\u001b`) {
		t.Errorf("Held.Error printed the owner raw: %q", msg)
	}
}

// Takes drops the oldest lines past the cap; TakesEvicted says how many.
func TestTakesEvictedCountsWhatTheCapDropped(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.takesPath(), []byte("{}\n{}\n{}\n{}\n{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := maxTakeLines
	maxTakeLines = 2
	defer func() { maxTakeLines = saved }()
	got, evicted, err := s.TakesEvicted()
	if err != nil || len(got) != 2 || evicted != 3 {
		t.Fatalf("TakesEvicted = %d records, %d evicted, %v; want 2, 3, nil", len(got), evicted, err)
	}
}

func FuzzDisplay(f *testing.F) {
	for _, s := range []string{"", "plain", "a\x1b[2Jb", "\u202e\u202e", "\U000e0041tag", "\xff\xfe", "tab\tnl\n"} {
		f.Add(s, 200, 800)
		f.Add(s, 3, 7)
	}
	f.Fuzz(func(t *testing.T, s string, maxRunes, maxBytes int) {
		maxRunes = (maxRunes%300 + 300) % 300
		maxBytes = (maxBytes%2000 + 2000) % 2000
		out := display(s, maxRunes, maxBytes)
		if !utf8.ValidString(out) {
			t.Fatalf("invalid UTF-8 out of %q: %q", s, out)
		}
		if len(out) > maxBytes+len("…") {
			t.Fatalf("%d bytes past the bound %d: %q", len(out), maxBytes, out)
		}
		for _, r := range strings.TrimSuffix(out, "…") {
			if !strconv.IsPrint(r) {
				t.Fatalf("unprintable %U survived in %q", r, out)
			}
		}
	})
}

func FuzzTailLines(f *testing.F) {
	for _, s := range []string{"", "a\n\n  \nb\nc\r\nd", "\n\n\n", "{}\n{}\n", "\xff\n \t\nx"} {
		f.Add([]byte(s), 2)
	}
	f.Fuzz(func(t *testing.T, b []byte, n int) {
		n = (n%64 + 64) % 64
		lines, older := tailLines(b, n)
		total := 0
		for _, l := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(l)) > 0 {
				total++
			}
		}
		if len(lines) > n || len(lines)+older != total {
			t.Fatalf("n=%d: %d lines + %d older != %d non-blank lines in %q", n, len(lines), older, total, b)
		}
		for _, l := range lines {
			if len(l) == 0 || len(bytes.TrimSpace(l)) != len(l) {
				t.Fatalf("a blank or untrimmed line %q came back", l)
			}
		}
	})
}

var textMember = regexp.MustCompile(`"text"[ \t]*:[ \t]*"`)

func FuzzHasTextString(f *testing.F) {
	for _, s := range []string{`{"text":"x"}`, `{"text" : "x"}`, `{"text":1}`, `"text"`, `"text"text":"`, ``, "\"text\"\t:\t\""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		if hasTextString(line) && !textMember.Match(line) {
			t.Fatalf("answered true for a line with no string text member: %q", line)
		}
	})
}

func FuzzFileMayConcern(f *testing.F) {
	for _, c := range [][2]string{{"o-r.lease", "o/r"}, {"zzz.lease", "o/r"}, {"", ""}, {"O_R.queue", "o/r"}, {"x.lease", ""}, {"\x00.lease", "\xff"}} {
		f.Add(c[0], c[1])
	}
	s := Store{Dir: f.TempDir()}
	f.Fuzz(func(t *testing.T, file, key string) {
		if key == "" && !s.fileMayConcern(file, key) {
			t.Fatalf("an empty key concerns every file, not %q", file)
		}
		// A file that IS the key's own file always concerns it.
		own := filepath.Base(s.path(key))
		if !s.fileMayConcern(own, key) {
			t.Fatalf("the file %q of key %q does not concern it", own, key)
		}
		_ = s.fileMayConcern(file, key)
	})
}
