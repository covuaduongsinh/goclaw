package memoryguard

import (
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func entry(tag string, size int) string {
	return "- " + tag + " " + strings.Repeat("x", size)
}

func TestMakeRoom_UnderBudgetUnchanged(t *testing.T) {
	prev := entry("a", 10)
	next := prev + "\n\n" + entry("b", 10)
	kept, evicted := MakeRoom(prev, next, 1000, testNow)
	if kept != next || len(evicted) != 0 {
		t.Fatalf("kept=%q evicted=%v", kept, evicted)
	}
}

func TestMakeRoom_EvictsOldestFirst_NeverTheNewEntry(t *testing.T) {
	a, b, c := entry("A", 100), entry("B", 100), entry("C", 100)
	prev := a + "\n\n" + b
	next := a + "\n\n" + b + "\n\n" + c
	kept, evicted := MakeRoom(prev, next, 260, testNow)
	if len(kept) > 260 {
		t.Fatalf("len(kept)=%d > budget", len(kept))
	}
	if strings.Contains(kept, "A ") || !strings.Contains(kept, "B ") || !strings.Contains(kept, "C ") {
		t.Fatalf("expected A evicted, B and C kept: %q", kept)
	}
	if len(evicted) != 1 || !strings.Contains(evicted[0], "A ") {
		t.Fatalf("evicted=%v", evicted)
	}
}

func TestMakeRoom_OrderSupersededThenExpiredThenOldest(t *testing.T) {
	old := entry("OLDEST", 80)
	exp := "- EXPIRED " + strings.Repeat("x", 80) + " (expires 2026-11-01)"
	sup := "- ~~SUPERSEDED " + strings.Repeat("x", 80) + "~~ (superseded 2026-12-01)"
	live := "- LIVE " + strings.Repeat("x", 80) + " (expires 2027-01-01)" // future expiry: not expired
	fresh := entry("FRESH", 80)
	prev := strings.Join([]string{old, exp, sup, live}, "\n\n")
	next := prev + "\n\n" + fresh

	// Room for ~3 entries: must drop superseded then expired, keep OLDEST/LIVE/FRESH.
	kept, evicted := MakeRoom(prev, next, 3*110, testNow)
	for _, want := range []string{"OLDEST", "LIVE", "FRESH"} {
		if !strings.Contains(kept, want) {
			t.Errorf("%s should be kept: %q", want, kept)
		}
	}
	for _, gone := range []string{"SUPERSEDED", "EXPIRED"} {
		if strings.Contains(kept, gone) {
			t.Errorf("%s should be evicted: %q", gone, kept)
		}
	}
	if len(evicted) != 2 || !strings.Contains(evicted[0], "SUPERSEDED") || !strings.Contains(evicted[1], "EXPIRED") {
		t.Fatalf("eviction order wrong: %v", evicted)
	}

	// Tighter budget: oldest regular entry goes next.
	kept, _ = MakeRoom(prev, next, 2*110, testNow)
	if strings.Contains(kept, "OLDEST") || !strings.Contains(kept, "FRESH") {
		t.Fatalf("tight: %q", kept)
	}
}

func TestMakeRoom_NewEntryProtectedEvenIfHuge(t *testing.T) {
	a := entry("A", 50)
	big := entry("BIG", 500)
	kept, evicted := MakeRoom(a, a+"\n\n"+big, 300, testNow)
	if !strings.Contains(kept, "BIG") {
		t.Fatalf("new entry dropped: %q", kept)
	}
	if strings.Contains(kept, "A ") || len(evicted) != 1 {
		t.Fatalf("kept=%q evicted=%v", kept, evicted)
	}
}

func TestMakeRoom_NothingEvictable_ReturnsUnchanged(t *testing.T) {
	// First write (no previous): every entry is new, nothing may be evicted.
	next := entry("A", 200) + "\n\n" + entry("B", 200)
	kept, evicted := MakeRoom("", next, 100, testNow)
	if kept != next || len(evicted) != 0 {
		t.Fatalf("kept=%q evicted=%v", kept, evicted)
	}
}

func TestMakeRoom_HeadingGroupsWithBody(t *testing.T) {
	prev := "## Học vụ\nLớp A 18h\n\n## Tuyển sinh\nChỉ tiêu 30 bé"
	next := prev + "\n\n## Mới\n" + strings.Repeat("y", 100)
	kept, evicted := MakeRoom(prev, next, 130, testNow)
	if strings.Contains(kept, "Học vụ") && len(evicted) > 0 {
		t.Fatalf("heading and body must be evicted together: kept=%q evicted=%v", kept, evicted)
	}
	for _, ev := range evicted {
		if strings.HasPrefix(strings.TrimSpace(ev), "## ") && !strings.Contains(ev, "\n") {
			t.Fatalf("heading evicted without body: %q", ev)
		}
	}
}

func TestMakeRoom_Idempotent(t *testing.T) {
	a, b := entry("A", 100), entry("B", 100)
	next := a + "\n\n" + b
	kept1, _ := MakeRoom(a, next, 150, testNow)
	kept2, ev2 := MakeRoom(kept1, kept1, 150, testNow)
	if kept1 != kept2 || len(ev2) != 0 {
		t.Fatalf("not stable: %q vs %q", kept1, kept2)
	}
}

func TestIsMemoryFile(t *testing.T) {
	for p, want := range map[string]bool{"MEMORY.md": true, "memory.md": true, "memory/archive.md": false, "memory/notes.md": false, "USER.md": false} {
		if got := isMainMemoryPath(p); got != want {
			t.Errorf("isMainMemoryPath(%q)=%v want %v", p, got, want)
		}
	}
}

func TestPrependArchive(t *testing.T) {
	got := prependArchive("## Đã lưu trước\nold", []string{"- x1", "- x2"}, testNow)
	if !strings.HasPrefix(got, "## Archived 2026-12-12") {
		t.Fatalf("header missing: %q", got)
	}
	if !strings.Contains(got, "- x1") || !strings.HasSuffix(got, "old") {
		t.Fatalf("content wrong: %q", got)
	}
}

func TestMakeRoom_SectionsMoveAsAWhole_TitleIsPinned(t *testing.T) {
	sec := func(name string, n int) string {
		return "## " + name + "\n\n- " + name + "-1 " + strings.Repeat("a", n) + "\n\n- " + name + "-2 " + strings.Repeat("b", n)
	}
	prev := "# Memory\n\n" + sec("Khach", 60) + "\n\n" + sec("Lop", 60)
	next := prev + "\n\n" + sec("Moi", 60)
	kept, evicted := MakeRoom(prev, next, 420, testNow)
	if !strings.HasPrefix(kept, "# Memory") {
		t.Fatalf("title must stay: %q", kept)
	}
	if strings.Contains(kept, "Khach-2") && !strings.Contains(kept, "## Khach") {
		t.Fatalf("section body kept without its heading: %q", kept)
	}
	if strings.Contains(kept, "## Khach") {
		t.Fatalf("oldest section should be evicted whole: %q", kept)
	}
	if len(evicted) != 1 || !strings.Contains(evicted[0], "## Khach") || !strings.Contains(evicted[0], "Khach-2") {
		t.Fatalf("evicted must carry heading and ALL its blocks: %v", evicted)
	}
	if !strings.Contains(kept, "## Moi") {
		t.Fatalf("new section must stay: %q", kept)
	}
}

func TestIsMainMemoryPath_Normalizes(t *testing.T) {
	for p, want := range map[string]bool{"./MEMORY.md": true, "MEMORY.md": true, "memory/../MEMORY.md": true, "sub/MEMORY.md": false} {
		if got := isMainMemoryPath(p); got != want {
			t.Errorf("isMainMemoryPath(%q)=%v want %v", p, got, want)
		}
	}
}
