package memoryguard

import (
	"context"
	"fmt"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// EpisodicTextUpdater is implemented by episodic stores that can rewrite summary text in place.
// It is optional (not part of store.EpisodicStore) so the core interface stays untouched.
type EpisodicTextUpdater interface {
	UpdateText(ctx context.Context, id, summary, l0 string, topics []string) error
}

// ScrubDeps are the stores a scrub run works against. ctx passed to Scrub must already carry the
// tenant (store.WithTenantID) so every store call is tenant-scoped.
type ScrubDeps struct {
	Memory   store.MemoryStore
	Episodic store.EpisodicStore // may be nil
	AgentIDs func(ctx context.Context) ([]string, error)
}

// ScrubOptions narrows or dry-runs a scrub.
type ScrubOptions struct {
	AgentID string // "" = every agent of the tenant
	DryRun  bool
}

// ScrubReport summarises a scrub run. It never contains document text or secret values.
type ScrubReport struct {
	DocsScanned     int
	DocsChanged     int
	EpisodicScanned int
	EpisodicChanged int
	Redactions      int
	Types           []string
	Errors          []string
}

const scrubEpisodicPage = 200

// Scrub applies RedactCredentials to data written before the guard existed. Only changed rows are
// rewritten, so it is idempotent and a re-run after a clean pass changes nothing.
func Scrub(ctx context.Context, deps ScrubDeps, opts ScrubOptions) (ScrubReport, error) {
	var rep ScrubReport
	agents, err := deps.AgentIDs(ctx)
	if err != nil {
		return rep, fmt.Errorf("list agents: %w", err)
	}
	note := func(st Stats) {
		rep.Redactions += st.Count
		for _, t := range st.Types {
			rep.Types = appendUnique(rep.Types, t)
		}
	}
	fail := func(format string, a ...any) { rep.Errors = append(rep.Errors, fmt.Sprintf(format, a...)) }
	updaterMissing := false

	if opts.AgentID != "" {
		// Scan the named agent directly: the agent list excludes soft-deleted agents, whose
		// (restorable) memory may still hold credentials.
		agents = []string{opts.AgentID}
	}

	for _, agentID := range agents {

		docs, err := deps.Memory.ListAllDocuments(ctx, agentID)
		if err != nil {
			fail("agent %s: list documents: %v", agentID, err)
		}
		for _, d := range docs {
			rep.DocsScanned++
			content, err := deps.Memory.GetDocument(ctx, agentID, d.UserID, d.Path)
			if err != nil {
				fail("agent %s: read %s: %v", agentID, d.Path, err)
				continue
			}
			redacted, st := RedactCredentials(content)
			if st.Count == 0 {
				continue
			}
			rep.DocsChanged++
			note(st)
			if opts.DryRun {
				continue
			}
			if err := deps.Memory.PutDocument(ctx, agentID, d.UserID, d.Path, redacted); err != nil {
				fail("agent %s: write %s: %v", agentID, d.Path, err)
				continue
			}
			if strings.HasSuffix(d.Path, ".md") {
				if err := deps.Memory.IndexDocument(ctx, agentID, d.UserID, d.Path); err != nil {
					fail("agent %s: reindex %s: %v", agentID, d.Path, err)
				}
			}
		}

		if deps.Episodic == nil {
			continue
		}
		updater, canUpdate := deps.Episodic.(EpisodicTextUpdater)
		for offset := 0; ; offset += scrubEpisodicPage {
			page, err := deps.Episodic.List(ctx, agentID, "", scrubEpisodicPage, offset)
			if err != nil {
				fail("agent %s: list episodic: %v", agentID, err)
				break
			}
			for _, ep := range page {
				rep.EpisodicScanned++
				summary, s1 := RedactCredentials(ep.Summary)
				l0, s2 := RedactCredentials(ep.L0Abstract)
				topics := make([]string, len(ep.KeyTopics))
				total := Stats{Count: s1.Count + s2.Count, Types: append(append([]string{}, s1.Types...), s2.Types...)}
				for i, t := range ep.KeyTopics {
					r, st := RedactCredentials(t)
					topics[i] = r
					total.Count += st.Count
					total.Types = append(total.Types, st.Types...)
				}
				if total.Count == 0 {
					continue
				}
				note(total)
				if opts.DryRun {
					rep.EpisodicChanged++
					continue
				}
				if !canUpdate {
					updaterMissing = true
					continue
				}
				if err := updater.UpdateText(ctx, ep.ID.String(), summary, l0, topics); err != nil {
					fail("agent %s: update episodic %s: %v", agentID, ep.ID, err)
					continue
				}
				rep.EpisodicChanged++
			}
			if len(page) < scrubEpisodicPage {
				break
			}
		}
	}
	if opts.AgentID != "" && rep.DocsScanned == 0 && rep.EpisodicScanned == 0 {
		fail("no memory documents or episodic summaries found for agent %s (wrong ID or wrong tenant?)", opts.AgentID)
	}
	if updaterMissing {
		fail("episodic store does not support in-place update: affected summaries were left unchanged")
	}
	return rep, nil
}
