package memoryguard

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type scrubMem struct {
	*fakeMem
	listed map[string][]store.DocumentInfo // agent -> docs
}

func (s *scrubMem) ListAllDocuments(_ context.Context, agentID string) ([]store.DocumentInfo, error) {
	return s.listed[agentID], nil
}

type scrubEpisodic struct {
	store.EpisodicStore
	byAgent map[string][]store.EpisodicSummary
	updated map[string]string // id -> summary
}

func (s *scrubEpisodic) List(_ context.Context, agentID, _ string, limit, offset int) ([]store.EpisodicSummary, error) {
	all := s.byAgent[agentID]
	if offset >= len(all) {
		return nil, nil
	}
	end := min(offset+limit, len(all))
	return all[offset:end], nil
}

func (s *scrubEpisodic) UpdateText(_ context.Context, id, summary, l0 string, topics []string) error {
	s.updated[id] = summary
	for agent, list := range s.byAgent { // persist like a real store would
		for i := range list {
			if list[i].ID.String() == id {
				s.byAgent[agent][i].Summary, s.byAgent[agent][i].L0Abstract, s.byAgent[agent][i].KeyTopics = summary, l0, topics
			}
		}
	}
	return nil
}

func newScrubFixture() (*scrubMem, *scrubEpisodic, ScrubDeps) {
	fm := newFakeMem()
	fm.docs["ag1|u1|memory/a.md"] = "mật khẩu: Matkhau@2026 SĐT 0912345678"
	fm.docs["ag1||MEMORY.md"] = "chuyện bình thường"
	mem := &scrubMem{fakeMem: fm, listed: map[string][]store.DocumentInfo{
		"ag1": {{Path: "memory/a.md", UserID: "u1"}, {Path: "MEMORY.md", UserID: ""}},
	}}
	id1, id2 := uuid.New(), uuid.New()
	ep := &scrubEpisodic{
		byAgent: map[string][]store.EpisodicSummary{"ag1": {
			{ID: id1, Summary: "token: abcdef123456789 ok", L0Abstract: "x"},
			{ID: id2, Summary: "sạch", L0Abstract: "sạch"},
		}},
		updated: map[string]string{},
	}
	return mem, ep, ScrubDeps{
		Memory: mem, Episodic: ep,
		AgentIDs: func(context.Context) ([]string, error) { return []string{"ag1"}, nil },
	}
}

func TestScrub_DryRunReportsButWritesNothing(t *testing.T) {
	mem, ep, deps := newScrubFixture()
	rep, err := Scrub(context.Background(), deps, ScrubOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.DocsScanned != 2 || rep.DocsChanged != 1 || rep.EpisodicScanned != 2 || rep.EpisodicChanged != 1 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Redactions < 2 {
		t.Fatalf("Redactions = %d", rep.Redactions)
	}
	if len(mem.order) != 0 || len(ep.updated) != 0 {
		t.Fatalf("dry run wrote: puts=%v updates=%v", mem.order, ep.updated)
	}
}

func TestScrub_RewritesChangedOnly(t *testing.T) {
	mem, ep, deps := newScrubFixture()
	rep, err := Scrub(context.Background(), deps, ScrubOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.DocsChanged != 1 || rep.EpisodicChanged != 1 || len(rep.Errors) != 0 {
		t.Fatalf("report = %+v", rep)
	}
	got := mem.docs["ag1|u1|memory/a.md"]
	if strings.Contains(got, "Matkhau") || !strings.Contains(got, "0912345678") {
		t.Fatalf("doc = %q", got)
	}
	if len(mem.order) != 1 || mem.order[0] != "memory/a.md" {
		t.Fatalf("only the dirty doc may be rewritten: %v", mem.order)
	}
	if len(mem.indexed) != 1 {
		t.Fatalf("rewritten doc must be re-indexed: %v", mem.indexed)
	}
	for _, s := range ep.updated {
		if strings.Contains(s, "abcdef123456789") {
			t.Fatalf("episodic still has secret: %q", s)
		}
	}
	// A second run finds nothing: scrub is idempotent.
	rep2, _ := Scrub(context.Background(), deps, ScrubOptions{})
	if rep2.DocsChanged != 0 || rep2.EpisodicChanged != 0 {
		t.Fatalf("not idempotent: %+v", rep2)
	}
}

func TestScrub_AgentFilter(t *testing.T) {
	_, _, deps := newScrubFixture()
	rep, _ := Scrub(context.Background(), deps, ScrubOptions{AgentID: "other"})
	if rep.DocsScanned != 0 || rep.EpisodicScanned != 0 {
		t.Fatalf("filter ignored: %+v", rep)
	}
	if len(rep.Errors) == 0 {
		t.Fatal("an --agent that matches nothing must be reported, not silently succeed")
	}
	// An agent missing from the list (e.g. soft-deleted) is still scanned when named explicitly.
	deps.AgentIDs = func(context.Context) ([]string, error) { return nil, nil }
	rep, _ = Scrub(context.Background(), deps, ScrubOptions{AgentID: "ag1", DryRun: true})
	if rep.DocsScanned != 2 {
		t.Fatalf("explicit agent not scanned: %+v", rep)
	}
}

func TestScrub_EpisodicWithoutUpdaterIsReportedNotSilent(t *testing.T) {
	_, _, deps := newScrubFixture()
	// Hide UpdateText by wrapping in a type that only exposes the base interface.
	deps.Episodic = struct{ store.EpisodicStore }{deps.Episodic}
	rep, err := Scrub(context.Background(), deps, ScrubOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.EpisodicChanged != 0 || len(rep.Errors) == 0 {
		t.Fatalf("expected a reported limitation, got %+v", rep)
	}
}
