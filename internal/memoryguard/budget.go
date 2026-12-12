package memoryguard

import (
	pathpkg "path"
	"regexp"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bootstrap"
)

// ArchivePath is where entries pushed out of MEMORY.md are kept. It is not auto-loaded into the
// prompt but stays reachable through memory_search.
const ArchivePath = "memory/archive.md"

var (
	expiresRe = regexp.MustCompile(`\(expires (\d{4}-\d{2}-\d{2})\)`)
)

// isMainMemoryPath reports whether path is the root MEMORY.md (the size-budgeted file).
func isMainMemoryPath(path string) bool {
	// "./MEMORY.md" and "memory/../MEMORY.md" are stored verbatim by the path normaliser but are
	// the same file; without Clean they would silently bypass the budget.
	path = pathpkg.Clean(path)
	return path == bootstrap.MemoryFile || path == bootstrap.MemoryAltFile
}

func isHeadingLine(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "#") }

func isHeadingOnly(block string) bool {
	for l := range strings.SplitSeq(block, "\n") {
		if !isHeadingLine(l) {
			return false
		}
	}
	return true
}

// isTitleOnly reports whether e is just a level-1 document title ("# Memory"). Titles are pinned.
func isTitleOnly(e string) bool {
	e = strings.TrimSpace(e)
	return !strings.Contains(e, "\n") && strings.HasPrefix(e, "# ")
}

// splitEntries breaks markdown into entries. Text under a heading forms one entry together with
// that heading (a section runs until the next heading or a "---" separator), so evicting it never
// strands a body without its heading. Text before any heading is split per blank-line block, and a
// leading "# Title" is its own (pinned) entry.
func splitEntries(s string) []string {
	var entries []string
	var section []string // blocks of the open section; nil when none is open
	var block []string

	closeSection := func() {
		if len(section) > 0 {
			entries = append(entries, strings.Join(section, "\n\n"))
			section = nil
		}
	}
	flushBlock := func() {
		if len(block) == 0 {
			return
		}
		b := strings.Join(block, "\n")
		block = nil
		switch {
		case isHeadingLine(b):
			// A heading directly after a heading-only block (e.g. "## A" then "### B") stays in the
			// same section; otherwise it opens a new one.
			if len(section) == 1 && isHeadingOnly(section[0]) {
				section = append(section, b)
				return
			}
			closeSection()
			if len(entries) == 0 && isTitleOnly(b) {
				entries = append(entries, b)
				return
			}
			section = []string{b}
		case len(section) > 0:
			section = append(section, b)
		default:
			entries = append(entries, b)
		}
	}

	for line := range strings.SplitSeq(s, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "---":
			flushBlock()
			closeSection()
		case t == "":
			flushBlock()
		default:
			block = append(block, line)
		}
	}
	flushBlock()
	closeSection()
	return entries
}

func joinEntries(entries []string) string { return strings.Join(entries, "\n\n") }

// MakeRoom keeps next within maxChars (bytes, matching the read-side budget in
// bootstrap.trimContent) by evicting old entries, and returns the entries it evicted in
// eviction order so the caller can archive them before the main file is written.
//
// Order: superseded → expired → oldest (document order). Entries that are new relative to prev
// are never evicted. If nothing is evictable, or next already fits, next is returned as is.
func MakeRoom(prev, next string, maxChars int, now time.Time) (kept string, evicted []string) {
	if maxChars <= 0 || len(next) <= maxChars {
		return next, nil
	}
	entries := splitEntries(next)
	if len(entries) == 0 {
		return next, nil
	}

	// An entry is protected if it was not present in prev (a multiset match, so a duplicated
	// entry counts once per occurrence).
	prevCount := map[string]int{}
	for _, e := range splitEntries(prev) {
		prevCount[strings.TrimSpace(e)]++
	}
	protected := make([]bool, len(entries))
	anyNew := false
	for i, e := range entries {
		k := strings.TrimSpace(e)
		if prevCount[k] > 0 {
			prevCount[k]--
			continue
		}
		protected[i] = true
		anyNew = true
	}
	if !anyNew {
		protected[len(entries)-1] = true // a rewrite that adds nothing still keeps the newest
	}
	for i, e := range entries {
		if isTitleOnly(e) {
			protected[i] = true // the document title is never archived
		}
	}

	today := now.UTC().Format("2006-01-02")
	class := func(e string) int {
		if strings.Contains(strings.ToLower(e), "(superseded") {
			return 0
		}
		if m := expiresRe.FindStringSubmatch(e); m != nil && m[1] < today {
			return 1
		}
		return 2
	}

	evict := make([]bool, len(entries))
	size := len(joinEntries(entries))
	sepLen := len("\n\n")
	for c := 0; c <= 2 && size > maxChars; c++ {
		for i, e := range entries {
			if size <= maxChars {
				break
			}
			if protected[i] || evict[i] || class(e) != c {
				continue
			}
			evict[i] = true
			evicted = append(evicted, e)
			size -= len(e)
			if size > 0 {
				size -= sepLen
			}
		}
	}
	if len(evicted) == 0 {
		return next, nil
	}

	remaining := make([]string, 0, len(entries)-len(evicted))
	for i, e := range entries {
		if !evict[i] {
			remaining = append(remaining, e)
		}
	}
	kept = joinEntries(remaining)
	if strings.HasSuffix(next, "\n") {
		kept += "\n"
	}
	return kept, evicted
}

// prependArchive puts evicted entries, under a dated heading, ahead of the existing archive.
func prependArchive(existing string, entries []string, now time.Time) string {
	block := "## Archived " + now.UTC().Format("2006-01-02") + "\n\n" + joinEntries(entries)
	if strings.TrimSpace(existing) == "" {
		return block
	}
	return block + "\n\n" + existing
}
