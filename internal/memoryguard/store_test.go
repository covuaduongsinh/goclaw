package memoryguard

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// fakeMem is an in-memory MemoryStore. Only the methods the guard touches are implemented;
// anything else would nil-panic, which is what we want to catch.
type fakeMem struct {
	store.MemoryStore
	docs       map[string]string
	order      []string // Put order
	indexed    []string
	failPutFor string
	failGetFor string
}

func newFakeMem() *fakeMem { return &fakeMem{docs: map[string]string{}} }

func (f *fakeMem) GetDocument(_ context.Context, agent, user, path string) (string, error) {
	if f.failGetFor != "" && path == f.failGetFor {
		return "", errors.New("connection reset")
	}
	v, ok := f.docs[agent+"|"+user+"|"+path]
	if !ok {
		return "", sql.ErrNoRows
	}
	return v, nil
}
func (f *fakeMem) PutDocument(_ context.Context, agent, user, path, content string) error {
	if f.failPutFor != "" && path == f.failPutFor {
		return errors.New("boom")
	}
	f.docs[agent+"|"+user+"|"+path] = content
	f.order = append(f.order, path)
	return nil
}
func (f *fakeMem) IndexDocument(_ context.Context, agent, user, path string) error {
	f.indexed = append(f.indexed, path)
	return nil
}

func (f *fakeMem) get(path string) string { return f.docs["a|u|"+path] }

func TestGuardedMemory_RedactsEveryPut(t *testing.T) {
	inner := newFakeMem()
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 20000 }}
	ctx := context.Background()

	for _, p := range []string{"MEMORY.md", "memory/notes.md", "memory/2026-12-12.md"} {
		if err := g.PutDocument(ctx, "a", "u", p, "dùng password: hunter2hunter2 và SĐT 0912345678"); err != nil {
			t.Fatal(err)
		}
		got := inner.get(p)
		if strings.Contains(got, "hunter2") {
			t.Errorf("%s: password stored: %q", p, got)
		}
		if !strings.Contains(got, "0912345678") {
			t.Errorf("%s: phone number must be kept: %q", p, got)
		}
	}
}

func TestGuardedMemory_BudgetArchivesBeforeWritingMain(t *testing.T) {
	inner := newFakeMem()
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 260 }}
	ctx := context.Background()

	a, b, c := entry("A", 100), entry("B", 100), entry("C", 100)
	if err := g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b); err != nil {
		t.Fatal(err)
	}
	if err := g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b+"\n\n"+c); err != nil {
		t.Fatal(err)
	}

	main := inner.get("MEMORY.md")
	if len(main) > 260 || strings.Contains(main, "A ") || !strings.Contains(main, "C ") {
		t.Fatalf("main wrong (len %d): %q", len(main), main)
	}
	arch := inner.get(ArchivePath)
	if !strings.Contains(arch, "- A ") {
		t.Fatalf("archive missing evicted entry: %q", arch)
	}

	// Archive must be written BEFORE the main file so a crash never loses an entry.
	lastMain, archAt := -1, -1
	for i, p := range inner.order {
		if p == "MEMORY.md" {
			lastMain = i
		}
		if p == ArchivePath {
			archAt = i
		}
	}
	if archAt == -1 || archAt > lastMain {
		t.Fatalf("archive must be written before main: order=%v", inner.order)
	}
	// Archive is searchable via memory_search → must be indexed.
	if len(inner.indexed) == 0 || inner.indexed[len(inner.indexed)-1] != ArchivePath {
		t.Fatalf("archive not indexed: %v", inner.indexed)
	}

	// A second eviction prepends to the existing archive instead of replacing it.
	d := entry("D", 100)
	cur := inner.get("MEMORY.md")
	if err := g.PutDocument(ctx, "a", "u", "MEMORY.md", cur+"\n\n"+d); err != nil {
		t.Fatal(err)
	}
	arch2 := inner.get(ArchivePath)
	if !strings.Contains(arch2, "- A ") || !strings.Contains(arch2, "- B ") {
		t.Fatalf("archive lost older entries: %q", arch2)
	}
}

func TestGuardedMemory_ArchiveFailureNeverDropsEntries(t *testing.T) {
	inner := newFakeMem()
	inner.failPutFor = ArchivePath
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 260 }}
	ctx := context.Background()
	a, b, c := entry("A", 100), entry("B", 100), entry("C", 100)
	_ = g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b)
	if err := g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b+"\n\n"+c); err != nil {
		t.Fatal(err)
	}
	main := inner.get("MEMORY.md")
	if !strings.Contains(main, "A ") || !strings.Contains(main, "C ") {
		t.Fatalf("entries dropped though archive failed: %q", main)
	}
}

func TestGuardedMemory_BudgetOnlyForMainFile(t *testing.T) {
	inner := newFakeMem()
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 50 }}
	big := entry("A", 100) + "\n\n" + entry("B", 100)
	_ = g.PutDocument(context.Background(), "a", "u", "memory/notes.md", big)
	if inner.get("memory/notes.md") != big || inner.get(ArchivePath) != "" {
		t.Fatal("budget must not apply to memory/*.md")
	}
}

func TestGuardedMemory_Unwrap(t *testing.T) {
	inner := newFakeMem()
	var s store.MemoryStore = &GuardedMemoryStore{MemoryStore: inner}
	if UnwrapMemory(s) != store.MemoryStore(inner) {
		t.Fatal("UnwrapMemory should return the inner store")
	}
	if UnwrapMemory(inner) != store.MemoryStore(inner) {
		t.Fatal("UnwrapMemory on a plain store is identity")
	}
}

type fakeEpisodic struct {
	store.EpisodicStore
	got *store.EpisodicSummary
}

func (f *fakeEpisodic) Create(_ context.Context, ep *store.EpisodicSummary) error {
	f.got = ep
	return nil
}

func TestGuardedEpisodic_RedactsSummaryAndAbstract(t *testing.T) {
	inner := &fakeEpisodic{}
	g := &GuardedEpisodicStore{EpisodicStore: inner}
	ep := &store.EpisodicSummary{
		Summary:    "Khách cho token: abcdef123456789 và SĐT 0912345678",
		L0Abstract: "password: hunter2hunter2",
		KeyTopics:  []string{"học phí", "api_key=zzzzzzzz9999"},
	}
	if err := g.Create(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if inner.got != ep {
		t.Fatal("must pass the same pointer so Create can populate ID")
	}
	all := ep.Summary + ep.L0Abstract + strings.Join(ep.KeyTopics, ",")
	for _, leak := range []string{"abcdef123456789", "hunter2", "zzzzzzzz9999"} {
		if strings.Contains(all, leak) {
			t.Errorf("leaked %q in %q", leak, all)
		}
	}
	if !strings.Contains(ep.Summary, "0912345678") || ep.KeyTopics[0] != "học phí" {
		t.Fatalf("business data altered: %+v", ep)
	}
}

func TestUnwrapEpisodic(t *testing.T) {
	inner := &fakeEpisodic{}
	if UnwrapEpisodic(&GuardedEpisodicStore{EpisodicStore: inner}) != store.EpisodicStore(inner) {
		t.Fatal("UnwrapEpisodic should return the inner store")
	}
}

func TestWrap_WrapsOnceAndHandlesNil(t *testing.T) {
	Wrap(nil, Options{}) // must not panic
	s := &store.Stores{Memory: newFakeMem(), Episodic: &fakeEpisodic{}}
	Wrap(s, Options{})
	Wrap(s, Options{}) // second call must not double wrap
	g, ok := s.Memory.(*GuardedMemoryStore)
	if !ok {
		t.Fatalf("Memory not wrapped: %T", s.Memory)
	}
	if _, nested := g.MemoryStore.(*GuardedMemoryStore); nested {
		t.Fatal("double wrapped")
	}
	if _, ok := s.Episodic.(*GuardedEpisodicStore); !ok {
		t.Fatalf("Episodic not wrapped: %T", s.Episodic)
	}
	Wrap(&store.Stores{}, Options{}) // nil members stay nil
}

func TestGuardedMemory_TransientArchiveReadErrorNeverOverwritesArchive(t *testing.T) {
	inner := newFakeMem()
	inner.docs["a|u|"+ArchivePath] = "## Archived 2026-01-01\n\n- precious old entry"
	inner.failGetFor = ArchivePath
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 260 }}
	ctx := context.Background()
	a, b, c := entry("A", 100), entry("B", 100), entry("C", 100)
	_ = g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b)
	if err := g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b+"\n\n"+c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(inner.docs["a|u|"+ArchivePath], "precious old entry") {
		t.Fatal("archive was overwritten after a transient read error")
	}
	if !strings.Contains(inner.get("MEMORY.md"), "A ") {
		t.Fatal("no entry may be evicted when the archive cannot be read")
	}
}

// journalMem additionally implements store.JournaledMemoryWriter and records what it was given.
type journalMem struct {
	*fakeMem
	puts    []journalCall
	deletes []journalCall
}

type journalCall struct {
	path    string
	content string
	meta    store.MemoryWriteMeta
}

func (j *journalMem) PutDocumentJournaled(_ context.Context, agent, user, path, content string, meta store.MemoryWriteMeta) error {
	j.puts = append(j.puts, journalCall{path, content, meta})
	j.fakeMem.docs[agent+"|"+user+"|"+path] = content
	return nil
}

func (j *journalMem) DeleteDocumentJournaled(_ context.Context, agent, user, path string, meta store.MemoryWriteMeta) error {
	j.deletes = append(j.deletes, journalCall{path: path, meta: meta})
	delete(j.fakeMem.docs, agent+"|"+user+"|"+path)
	return nil
}

func TestGuardedMemory_JournaledWritesCarryActorAndRedactor(t *testing.T) {
	inner := &journalMem{fakeMem: newFakeMem()}
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 20000 }}
	ctx := store.WithMemoryWrite(context.Background(), store.MemoryWriteInfo{Actor: store.MemoryActorUser, Ref: "alice"})

	if err := g.PutDocument(ctx, "a", "u", "memory/n.md", "password: hunter2hunter2"); err != nil {
		t.Fatal(err)
	}
	if len(inner.puts) != 1 {
		t.Fatalf("puts = %d", len(inner.puts))
	}
	c := inner.puts[0]
	if strings.Contains(c.content, "hunter2") {
		t.Fatalf("journaled put got raw content: %q", c.content)
	}
	if c.meta.Actor != "user" || c.meta.ActorRef != "alice" {
		t.Fatalf("meta = %+v", c.meta)
	}
	if c.meta.Redact == nil {
		t.Fatal("Redact must be set so legacy before-content is scrubbed before journaling")
	}
	if got, _ := RedactCredentials("x"); got != "x" || c.meta.Redact("password: hunter2hunter2") == "password: hunter2hunter2" {
		t.Fatal("Redact func does not redact")
	}

	// Default actor when the caller did not say who is writing.
	_ = g.PutDocument(context.Background(), "a", "u", "memory/m.md", "hi")
	if inner.puts[1].meta.Actor != "system" {
		t.Fatalf("default actor = %q", inner.puts[1].meta.Actor)
	}

	if err := g.DeleteDocument(ctx, "a", "u", "memory/n.md"); err != nil {
		t.Fatal(err)
	}
	if len(inner.deletes) != 1 || inner.deletes[0].meta.Actor != "user" {
		t.Fatalf("deletes = %+v", inner.deletes)
	}
}

func TestGuardedMemory_ArchiveWriteIsJournaledAsArchiveOp(t *testing.T) {
	inner := &journalMem{fakeMem: newFakeMem()}
	g := &GuardedMemoryStore{MemoryStore: inner, MaxChars: func() int { return 260 }}
	ctx := context.Background()
	a, b, c := entry("A", 100), entry("B", 100), entry("C", 100)
	_ = g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b)
	_ = g.PutDocument(ctx, "a", "u", "MEMORY.md", a+"\n\n"+b+"\n\n"+c)

	var archive *journalCall
	for i := range inner.puts {
		if inner.puts[i].path == ArchivePath {
			archive = &inner.puts[i]
		}
	}
	if archive == nil || archive.meta.Op != store.MemoryOpArchive {
		t.Fatalf("archive put missing or wrong op: %+v", archive)
	}
}
