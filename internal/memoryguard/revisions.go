package memoryguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

var (
	// ErrRevisionNotFound is returned when the revision is missing or belongs to another agent/tenant.
	ErrRevisionNotFound = errors.New("memory revision not found")
	// ErrRevisionForbidden is returned when a non-admin tries to undo another user's revision.
	ErrRevisionForbidden = errors.New("memory revision belongs to another user")
	// ErrRevisionNoop is returned when the document is already in the state the undo would restore.
	ErrRevisionNoop = errors.New("memory revision has nothing to restore")
	// ErrRevisionConflict is returned when the document changed after the revision (undo the newer changes first).
	ErrRevisionConflict = errors.New("memory document changed after this revision")
	// ErrRevisionNotUndoable is returned for archive revisions: undoing one would drop entries that
	// were already evicted from the main file.
	ErrRevisionNotUndoable = errors.New("memory revision cannot be undone")
)

// RevisionService lists and undoes memory journal entries. Memory must be the guarded store so
// that undo writes are redacted and journaled themselves.
type RevisionService struct {
	Revisions store.MemoryRevisionStore
	Memory    store.MemoryStore
}

// Undo restores the document to its state before revision revID. Admins may undo anything in the
// tenant; others only their own user's documents. The undo is itself journaled (op "undo").
// KG facts extracted from the undone content are intentionally not deleted.
func (s *RevisionService) Undo(ctx context.Context, agentID, revID uuid.UUID, requester string, admin bool) (*store.MemoryRevision, error) {
	rev, err := s.Revisions.Get(ctx, revID)
	if err != nil || rev == nil || rev.AgentID != agentID {
		return nil, ErrRevisionNotFound
	}
	if !admin && rev.UserID != requester {
		return nil, ErrRevisionForbidden
	}
	if rev.Op == store.MemoryOpArchive {
		return nil, ErrRevisionNotUndoable
	}
	// Only the latest change to a document can be undone: the current content must still be what
	// this revision produced. Otherwise restoring "before" would silently discard newer edits.
	curHash := ""
	if cur, gerr := s.Memory.GetDocument(ctx, agentID.String(), rev.UserID, rev.Path); gerr == nil {
		curHash = store.MemoryContentHash(cur)
	} else if !errors.Is(gerr, sql.ErrNoRows) {
		return nil, fmt.Errorf("undo read current: %w", gerr)
	}
	if curHash == rev.BeforeHash {
		return nil, ErrRevisionNoop
	}
	if curHash != rev.AfterHash {
		return nil, ErrRevisionConflict
	}
	wctx := store.WithMemoryWrite(ctx, store.MemoryWriteInfo{Actor: store.MemoryActorUser, Ref: requester, Op: store.MemoryOpUndo})
	aid := agentID.String()
	if rev.BeforeHash == "" {
		// The document did not exist before: undoing removes it.
		if err := s.Memory.DeleteDocument(wctx, aid, rev.UserID, rev.Path); err != nil {
			return nil, fmt.Errorf("undo delete: %w", err)
		}
		return rev, nil
	}
	if err := s.Memory.PutDocument(wctx, aid, rev.UserID, rev.Path, rev.BeforeContent); err != nil {
		return nil, fmt.Errorf("undo restore: %w", err)
	}
	if err := s.Memory.IndexDocument(wctx, aid, rev.UserID, rev.Path); err != nil {
		slog.Warn("memory.undo_reindex_failed", "path", rev.Path, "error", err)
	}
	return rev, nil
}
