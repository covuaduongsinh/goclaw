package memoryguard

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type revStore struct {
	store.MemoryRevisionStore
	revs map[uuid.UUID]*store.MemoryRevision
}

func (r *revStore) Get(_ context.Context, id uuid.UUID) (*store.MemoryRevision, error) {
	if v, ok := r.revs[id]; ok {
		return v, nil
	}
	return nil, errors.New("nf")
}

type undoMem struct {
	store.MemoryStore
	cur           *string // current document content (nil = absent)
	put, del, idx []string
	info          store.MemoryWriteInfo
}

func (m *undoMem) GetDocument(context.Context, string, string, string) (string, error) {
	if m.cur == nil {
		return "", sql.ErrNoRows
	}
	return *m.cur, nil
}
func (m *undoMem) PutDocument(ctx context.Context, _, u, p, c string) error {
	m.put = append(m.put, u+"|"+p+"|"+c)
	m.info = store.MemoryWriteInfoFromContext(ctx)
	return nil
}
func (m *undoMem) DeleteDocument(_ context.Context, _, u, p string) error {
	m.del = append(m.del, u+"|"+p)
	return nil
}
func (m *undoMem) IndexDocument(_ context.Context, _, u, p string) error {
	m.idx = append(m.idx, u+"|"+p)
	return nil
}

func sp(s string) *string { return &s }

func TestRevisionUndo(t *testing.T) {
	agent := uuid.New()
	h := store.MemoryContentHash
	upd := &store.MemoryRevision{ID: uuid.New(), AgentID: agent, UserID: "alice", Path: "MEMORY.md", Op: "update", BeforeHash: h("old"), BeforeContent: "old", AfterHash: h("new")}
	crt := &store.MemoryRevision{ID: uuid.New(), AgentID: agent, UserID: "alice", Path: "n.md", Op: "create", AfterHash: h("x")}
	del := &store.MemoryRevision{ID: uuid.New(), AgentID: agent, UserID: "alice", Path: "d.md", Op: "delete", BeforeHash: h("gone"), BeforeContent: "gone"}
	arc := &store.MemoryRevision{ID: uuid.New(), AgentID: agent, Path: "memory/archive.md", Op: "archive", AfterHash: h("a")}
	other := &store.MemoryRevision{ID: uuid.New(), AgentID: uuid.New(), Path: "x", BeforeHash: "h"}
	rs := &revStore{revs: map[uuid.UUID]*store.MemoryRevision{}}
	for _, r := range []*store.MemoryRevision{upd, crt, del, arc, other} {
		rs.revs[r.ID] = r
	}
	ctx := context.Background()
	run := func(cur *string, rev *store.MemoryRevision, user string, admin bool) (*undoMem, error) {
		m := &undoMem{cur: cur}
		_, err := (&RevisionService{Revisions: rs, Memory: m}).Undo(ctx, agent, rev.ID, user, admin)
		return m, err
	}

	m, err := run(sp("new"), upd, "alice", false)
	if err != nil || len(m.put) != 1 || m.put[0] != "alice|MEMORY.md|old" || len(m.idx) != 1 {
		t.Fatalf("restore: %v %v %v", err, m.put, m.idx)
	}
	if m.info.Op != store.MemoryOpUndo || m.info.Actor != store.MemoryActorUser || m.info.Ref != "alice" {
		t.Fatalf("info %+v", m.info)
	}
	if m, err = run(sp("x"), crt, "alice", false); err != nil || len(m.del) != 1 {
		t.Fatalf("undo create: %v %v", err, m.del)
	}
	if m, err = run(nil, del, "alice", false); err != nil || len(m.put) != 1 || m.put[0] != "alice|d.md|gone" {
		t.Fatalf("undo delete: %v %v", err, m.put)
	}
	if _, err = run(sp("edited later"), upd, "alice", false); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	if _, err = run(sp("old"), upd, "alice", false); !errors.Is(err, ErrRevisionNoop) {
		t.Fatalf("want noop, got %v", err)
	}
	if _, err = run(nil, crt, "alice", false); !errors.Is(err, ErrRevisionNoop) {
		t.Fatalf("undo create of already-missing doc: %v", err)
	}
	if _, err = run(sp("a"), arc, "alice", true); !errors.Is(err, ErrRevisionNotUndoable) {
		t.Fatalf("archive: %v", err)
	}
	if _, err = run(sp("new"), upd, "bob", false); !errors.Is(err, ErrRevisionForbidden) {
		t.Fatalf("want forbidden, got %v", err)
	}
	if _, err = run(sp("new"), upd, "bob", true); err != nil {
		t.Fatalf("admin: %v", err)
	}
	if _, err = run(sp("new"), other, "alice", true); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("cross-agent: %v", err)
	}
	m = &undoMem{}
	if _, err = (&RevisionService{Revisions: rs, Memory: m}).Undo(ctx, agent, uuid.New(), "alice", true); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("missing: %v", err)
	}
}
