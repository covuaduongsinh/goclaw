package memoryguard

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bootstrap"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Options configures Wrap.
type Options struct {
	// MaxChars returns the byte budget for MEMORY.md at write time (config memory.max_chars).
	// nil or a non-positive result falls back to bootstrap.DefaultMaxCharsPerFile, so reads
	// never truncate a file that this guard accepted.
	MaxChars func() int
}

// GuardedMemoryStore redacts credentials on every PutDocument and keeps MEMORY.md within budget
// by archiving old entries first. All other methods pass straight through.
type GuardedMemoryStore struct {
	store.MemoryStore
	MaxChars func() int
}

// Unwrap returns the underlying store (for callers that need concrete-type features such as
// PGMemoryStore.UpdateChunkConfig or BackfillEmbeddings).
func (g *GuardedMemoryStore) Unwrap() store.MemoryStore { return g.MemoryStore }

func (g *GuardedMemoryStore) maxChars() int {
	if g.MaxChars != nil {
		if n := g.MaxChars(); n > 0 {
			return n
		}
	}
	return bootstrap.DefaultMaxCharsPerFile
}

func (g *GuardedMemoryStore) PutDocument(ctx context.Context, agentID, userID, path, content string) error {
	redacted, st := RedactCredentials(content)
	logRedaction(store.TenantIDFromContext(ctx).String(), agentID, path, st)
	if isMainMemoryPath(path) {
		redacted = g.makeRoom(ctx, agentID, userID, path, redacted)
	}
	return g.put(ctx, agentID, userID, path, redacted, "")
}

// writeMeta describes the current write for the journal. op overrides the context's op
// (used for archive writes).
func writeMeta(ctx context.Context, op string) store.MemoryWriteMeta {
	info := store.MemoryWriteInfoFromContext(ctx)
	if op == "" {
		op = info.Op
	}
	meta := store.MemoryWriteMeta{Op: op, Actor: info.Actor, ActorRef: info.Ref, Redact: redactString}
	if rc := store.RunContextFromCtx(ctx); rc != nil {
		meta.RunID = rc.RunID
	}
	return meta
}

func redactString(s string) string { out, _ := RedactCredentials(s); return out }

// put writes through the store's atomic journaled path when it has one, else a plain write.
func (g *GuardedMemoryStore) put(ctx context.Context, agentID, userID, path, content, op string) error {
	if w, ok := g.MemoryStore.(store.JournaledMemoryWriter); ok {
		return w.PutDocumentJournaled(ctx, agentID, userID, path, content, writeMeta(ctx, op))
	}
	return g.MemoryStore.PutDocument(ctx, agentID, userID, path, content)
}

// DeleteDocument journals the deletion (with the deleted content) when the store supports it.
func (g *GuardedMemoryStore) DeleteDocument(ctx context.Context, agentID, userID, path string) error {
	if w, ok := g.MemoryStore.(store.JournaledMemoryWriter); ok {
		return w.DeleteDocumentJournaled(ctx, agentID, userID, path, writeMeta(ctx, ""))
	}
	return g.MemoryStore.DeleteDocument(ctx, agentID, userID, path)
}

// makeRoom archives evicted entries (archive first, main file afterwards) and returns the content
// to write to the main file. On any archive failure it returns content untouched: an oversize file
// is still readable (read-side truncation is the safety net), a dropped entry is not recoverable.
func (g *GuardedMemoryStore) makeRoom(ctx context.Context, agentID, userID, path, content string) string {
	max := g.maxChars()
	if len(content) <= max {
		return content
	}
	prev, _ := g.MemoryStore.GetDocument(ctx, agentID, userID, path) // missing doc → ""
	now := time.Now()
	kept, evicted := MakeRoom(prev, content, max, now)
	if len(evicted) == 0 {
		return content
	}
	existing, err := g.MemoryStore.GetDocument(ctx, agentID, userID, ArchivePath)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		// A transient read failure must not be mistaken for "no archive yet": writing a fresh
		// archive would overwrite (destroy) every entry archived earlier.
		slog.Warn("memory.archive_read_failed", "agent", agentID, "path", path, "error", err)
		return content
	}
	if err := g.put(ctx, agentID, userID, ArchivePath, prependArchive(existing, evicted, now), store.MemoryOpArchive); err != nil {
		slog.Warn("memory.archive_failed", "agent", agentID, "path", path, "error", err)
		return content
	}
	if err := g.MemoryStore.IndexDocument(ctx, agentID, userID, ArchivePath); err != nil {
		// Non-fatal: the document is saved; search will catch up on the next index pass.
		slog.Warn("memory.archive_index_failed", "agent", agentID, "error", err)
	}
	slog.Info("memory.archived", "agent", agentID, "path", path, "entries", len(evicted))
	return kept
}

// GuardedEpisodicStore redacts credentials from summaries before they are stored.
type GuardedEpisodicStore struct {
	store.EpisodicStore
}

// Unwrap returns the underlying store.
func (g *GuardedEpisodicStore) Unwrap() store.EpisodicStore { return g.EpisodicStore }

// Create redacts in place (not on a copy) because callers read ep.ID back after Create.
func (g *GuardedEpisodicStore) Create(ctx context.Context, ep *store.EpisodicSummary) error {
	if ep != nil {
		var total Stats
		redact := func(s string) string {
			out, st := RedactCredentials(s)
			total.Count += st.Count
			for _, t := range st.Types {
				total.Types = appendUnique(total.Types, t)
			}
			return out
		}
		ep.Summary = redact(ep.Summary)
		ep.L0Abstract = redact(ep.L0Abstract)
		for i, t := range ep.KeyTopics {
			ep.KeyTopics[i] = redact(t)
		}
		logRedaction(ep.TenantID.String(), ep.AgentID.String(), "episodic", total)
	}
	return g.EpisodicStore.Create(ctx, ep)
}

func appendUnique(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// UnwrapMemory returns the store beneath any guard layers.
func UnwrapMemory(s store.MemoryStore) store.MemoryStore {
	for {
		g, ok := s.(*GuardedMemoryStore)
		if !ok {
			return s
		}
		s = g.MemoryStore
	}
}

// UnwrapEpisodic returns the store beneath any guard layers.
func UnwrapEpisodic(s store.EpisodicStore) store.EpisodicStore {
	for {
		g, ok := s.(*GuardedEpisodicStore)
		if !ok {
			return s
		}
		s = g.EpisodicStore
	}
}

// Wrap installs the guards on s.Memory and s.Episodic (nil members stay nil; wrapping twice is a
// no-op). Call it once, right after the stores are built, before anything captures them.
func Wrap(s *store.Stores, opts Options) {
	if s == nil {
		return
	}
	if s.Memory != nil {
		if _, ok := s.Memory.(*GuardedMemoryStore); !ok {
			s.Memory = &GuardedMemoryStore{MemoryStore: s.Memory, MaxChars: opts.MaxChars}
		}
	}
	if s.Episodic != nil {
		if _, ok := s.Episodic.(*GuardedEpisodicStore); !ok {
			s.Episodic = &GuardedEpisodicStore{EpisodicStore: s.Episodic}
		}
	}
}
