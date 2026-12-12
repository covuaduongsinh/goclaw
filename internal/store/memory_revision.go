package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Revision operations recorded in the memory journal.
const (
	MemoryOpCreate  = "create"
	MemoryOpUpdate  = "update"
	MemoryOpDelete  = "delete"
	MemoryOpArchive = "archive"
	MemoryOpUndo    = "undo"
)

// Actors that can change a memory document.
const (
	MemoryActorAgent         = "agent"
	MemoryActorUser          = "user"
	MemoryActorSystem        = "system"
	MemoryActorConsolidation = "consolidation"
)

// MemoryRevision is one entry of the append-only journal of memory document changes.
// Contents are credential-redacted. List results omit BeforeContent/AfterContent (they can be
// large); use Get for the full record.
type MemoryRevision struct {
	ID            uuid.UUID `json:"id" db:"id"`
	TenantID      uuid.UUID `json:"tenant_id" db:"tenant_id"`
	AgentID       uuid.UUID `json:"agent_id" db:"agent_id"`
	UserID        string    `json:"user_id,omitempty" db:"user_id"` // "" = shared (agent-level) document
	Path          string    `json:"path" db:"path"`
	Op            string    `json:"op" db:"op"`
	BeforeHash    string    `json:"before_hash,omitempty" db:"before_hash"` // "" = document did not exist
	AfterHash     string    `json:"after_hash,omitempty" db:"after_hash"`   // "" = document no longer exists
	BeforeContent string    `json:"before_content,omitempty" db:"before_content"`
	AfterContent  string    `json:"after_content,omitempty" db:"after_content"`
	Actor         string    `json:"actor" db:"actor"`
	ActorRef      string    `json:"actor_ref,omitempty" db:"actor_ref"`
	RunID         string    `json:"run_id,omitempty" db:"run_id"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

// MemoryRevisionFilter selects revisions. All queries are scoped to the tenant in ctx.
type MemoryRevisionFilter struct {
	AgentID uuid.UUID
	Path    string // "" = any path
	// UserID restricts to one user's documents when OnlyUser is true ("" then means shared docs).
	UserID   string
	OnlyUser bool
	Before   time.Time // keyset cursor: only revisions older than this (zero = from newest)
	Limit    int       // default 50, max 200
}

// MemoryRevisionStore persists the journal. Implementations MUST scope every query by the tenant
// in ctx (store.TenantIDFromContext).
type MemoryRevisionStore interface {
	Append(ctx context.Context, rev *MemoryRevision) error
	List(ctx context.Context, f MemoryRevisionFilter) ([]MemoryRevision, error)
	Get(ctx context.Context, id uuid.UUID) (*MemoryRevision, error)
	// PurgeOlderThan deletes revisions older than cutoff for the tenant in ctx.
	PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}

// MemoryWriteMeta describes a write for the journal.
type MemoryWriteMeta struct {
	Op       string // "" = derived (create/update/delete)
	Actor    string
	ActorRef string
	RunID    string
	// Redact scrubs text before it is journaled (legacy rows may predate redaction). nil = as is.
	Redact func(string) string
}

// JournaledMemoryWriter is implemented by memory stores that can write a document and append its
// revision in ONE transaction, so a journaled change never exists without its journal entry.
type JournaledMemoryWriter interface {
	PutDocumentJournaled(ctx context.Context, agentID, userID, path, content string, meta MemoryWriteMeta) error
	DeleteDocumentJournaled(ctx context.Context, agentID, userID, path string, meta MemoryWriteMeta) error
}

// --- write-info context (who is writing) ---

type memoryWriteInfoKey struct{}

// MemoryWriteInfo identifies the writer of memory documents for the journal.
type MemoryWriteInfo struct {
	Actor string
	Ref   string // user id, worker name, …
	Op    string // optional override (e.g. "undo")
}

// WithMemoryWrite returns a context whose memory writes are journaled under info.
func WithMemoryWrite(ctx context.Context, info MemoryWriteInfo) context.Context {
	return context.WithValue(ctx, memoryWriteInfoKey{}, info)
}

// MemoryWriteInfoFromContext returns the writer info, defaulting to the system actor.
func MemoryWriteInfoFromContext(ctx context.Context) MemoryWriteInfo {
	if v, ok := ctx.Value(memoryWriteInfoKey{}).(MemoryWriteInfo); ok && v.Actor != "" {
		return v
	}
	return MemoryWriteInfo{Actor: MemoryActorSystem}
}

// MemoryContentHash is the hash recorded in revisions (same formula as memory.ContentHash).
func MemoryContentHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h[:16])
}

// NewMemoryRevision builds the journal entry for a write. before/after are nil when the document
// did not exist / no longer exists. It returns nil when nothing changed (identical content), so
// rewrites of the same text do not flood the journal.
func NewMemoryRevision(tenantID, agentID uuid.UUID, userID, path string, before, after *string, meta MemoryWriteMeta) *MemoryRevision {
	red := func(s string) string {
		if meta.Redact != nil {
			return meta.Redact(s)
		}
		return s
	}
	rev := &MemoryRevision{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AgentID: agentID, UserID: userID, Path: path,
		Actor: meta.Actor, ActorRef: meta.ActorRef, RunID: meta.RunID, CreatedAt: time.Now().UTC(),
	}
	if rev.Actor == "" {
		rev.Actor = MemoryActorSystem
	}
	if before != nil {
		rev.BeforeContent = red(*before)
		rev.BeforeHash = MemoryContentHash(*before)
	}
	if after != nil {
		rev.AfterContent = red(*after)
		rev.AfterHash = MemoryContentHash(*after)
	}
	if before != nil && after != nil && *before == *after {
		return nil
	}
	switch {
	case meta.Op != "":
		rev.Op = meta.Op
	case before == nil:
		rev.Op = MemoryOpCreate
	case after == nil:
		rev.Op = MemoryOpDelete
	default:
		rev.Op = MemoryOpUpdate
	}
	return rev
}
