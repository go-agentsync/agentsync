package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/go-agentsync/agentsync/lease"
)

// Memories that nothing points at.
//
// mem-verify repairs what THIS session registered. It cannot repair what
// another session wrote and a third overwrote, and those accumulate: 64 of 679
// were unreachable when this was written, holding real work nobody could find
// again.
//
// ⛔ Reachability is TRANSITIVE. A memory linked from a memory linked from the
// index is reachable, and the fleet deliberately uses hub files to keep the
// index small enough to be read at all. Counting only what MEMORY.md mentions
// reported 351 unreachable when the true number was 64 -- and would have sent
// somebody reorganising five times more than was broken.

// linkRE matches both spellings a memory uses to point at another: the
// markdown link the index carries, and the [[wikilink]] a body carries.
//
// The dot is IN the class on purpose. Names like go-filesystems-v0.1.0 exist,
// and a class without it reports them as unreachable when they are merely
// spelled with a version in them -- the instrument inventing the defect.
var linkRE = regexp.MustCompile(`\(([a-z0-9._-]+\.md)\)|\[\[([a-z0-9._-]+)\]\]`)

// linksIn returns every memory named by one file.
//
// ⛔ Read through lease.ReadIndexFile: os.ReadFile on a FIFO at MEMORY.md never
// returned, and held a file of any size. A file that is not there names nothing
// (nil, nil); one that is there and REFUSED is an error naming it -- a scan that
// could not read reported "no links", i.e. every memory an orphan.
func linksIn(path string) ([]string, error) {
	b, err := lease.ReadIndexFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range linkRE.FindAllStringSubmatch(string(b), -1) {
		switch {
		case m[1] != "":
			out = append(out, m[1])
		case m[2] != "":
			out = append(out, m[2]+".md")
		}
	}
	return out, nil
}

// memoriesIn lists the memory files beside an index. MEMORY.md is the index
// itself, not a memory.
func memoriesIn(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}
	all := map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasSuffix(n, ".md") && n != "MEMORY.md" {
			all[n] = true
		}
	}
	return all, nil
}

// reachableFrom walks the index breadth-first, following links through
// whatever they reach. A memory named by an unreachable memory is still
// unreachable.
//
// ⛔ This is the ONE definition of reachability, and every command must use
// it. mem-verify had its own one-hop version and therefore disagreed with this
// one about every memory a hub file holds -- it called them missing and put
// their index rows back, which undoes the only compaction that keeps MEMORY.md
// short enough to be read. Two answers to one question is how the index grew
// past its read limit.
func reachableFrom(index, dir string, all map[string]bool) (map[string]bool, error) {
	reached := map[string]bool{}
	frontier, err := linksIn(index)
	if err != nil {
		return nil, err
	}
	for len(frontier) > 0 {
		var next []string
		for _, n := range frontier {
			if reached[n] || !all[n] {
				continue
			}
			reached[n] = true
			more, err := linksIn(filepath.Join(dir, n))
			if err != nil {
				return nil, err
			}
			next = append(next, more...)
		}
		frontier = next
	}
	return reached, nil
}

// orphansIndex is a variable so a test can make memoryIndex answer "" -- which
// it does only when the working directory cannot be read, and platforms
// disagree about when that is. Production value: the plain call.
var orphansIndex = memoryIndex

func orphans(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: agentsync orphans")
	}
	index := orphansIndex()
	if index == "" {
		return fmt.Errorf("agentsync: no memory index for this directory")
	}
	dir := filepath.Dir(index)

	all, err := memoriesIn(dir)
	if err != nil {
		return err
	}
	reached, err := reachableFrom(index, dir, all)
	if err != nil {
		return err
	}

	var lost []string
	for n := range all {
		if !reached[n] {
			lost = append(lost, n)
		}
	}
	sort.Strings(lost)

	fmt.Printf("%d memories, %d reachable, %d unreachable\n", len(all), len(reached), len(lost))
	for _, n := range lost {
		fmt.Printf("  %s\n", lease.Display(strings.TrimSuffix(n, ".md")))
	}
	if len(lost) > 0 {
		// Not an error: this is a report, and a caller scripting it wants the
		// count on stdout rather than a non-zero status it has to special-case.
		fmt.Println("\nnothing points at these. A hub file naming them costs ONE index line;")
		fmt.Println("adding one line each makes the index harder to read, which is what lost them.")
	}
	return nil
}
