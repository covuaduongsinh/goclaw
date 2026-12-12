//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestSQLiteMemoryJournal_PutDeleteListUndoScope(t *testing.T) {
	db := openTestDB(t)
	if err := EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	tenantA, tenantB := uuid.New(), uuid.New()
	agentA := uuid.New()
	ctxA := store.WithTenantID(context.Background(), tenantA)
	ctxB := store.WithTenantID(context.Background(), tenantB)
	for i, id := range []uuid.UUID{tenantA, tenantB} {
		if _, err := db.Exec(`INSERT INTO tenants (id, name, slug, status) VALUES (?, ?, ?, ?)`, id.String(), "T", "t-"+id.String()[:8], "active"); err != nil {
			t.Fatalf("tenant %d: %v", i, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO agents (id, agent_key, display_name, owner_id, model, tenant_id) VALUES (?, ?, ?, ?, ?, ?)`, agentA.String(), "a", "A", "o", "m", tenantA.String()); err != nil {
		t.Fatal(err)
	}

	mem := NewSQLiteMemoryStore(db)
	revs := NewSQLiteMemoryRevisionStore(db)
	aid := agentA.String()
	redact := func(s string) string { return strings.ReplaceAll(s, "SECRET", "[REDACTED]") }
	meta := store.MemoryWriteMeta{Actor: store.MemoryActorUser, ActorRef: "alice", Redact: redact}

	if err := mem.PutDocumentJournaled(ctxA, aid, "alice", "MEMORY.md", "v1 SECRET", meta); err != nil {
		t.Fatal(err)
	}
	if err := mem.PutDocumentJournaled(ctxA, aid, "alice", "MEMORY.md", "v2", meta); err != nil {
		t.Fatal(err)
	}
	if err := mem.PutDocumentJournaled(ctxA, aid, "alice", "MEMORY.md", "v2", meta); err != nil { // unchanged: no revision
		t.Fatal(err)
	}
	if err := mem.PutDocumentJournaled(ctxA, aid, "", "shared.md", "s", meta); err != nil {
		t.Fatal(err)
	}
	if err := mem.DeleteDocumentJournaled(ctxA, aid, "alice", "MEMORY.md", meta); err != nil {
		t.Fatal(err)
	}

	all, err := revs.List(ctxA, store.MemoryRevisionFilter{AgentID: agentA})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 { // create, update, create(shared), delete
		t.Fatalf("want 4 revisions, got %d: %+v", len(all), all)
	}
	if all[0].Op != store.MemoryOpDelete || all[0].Actor != store.MemoryActorUser || all[0].ActorRef != "alice" {
		t.Fatalf("newest = %+v", all[0])
	}
	own, _ := revs.List(ctxA, store.MemoryRevisionFilter{AgentID: agentA, OnlyUser: true, UserID: "alice"})
	shared, _ := revs.List(ctxA, store.MemoryRevisionFilter{AgentID: agentA, OnlyUser: true, UserID: ""})
	if len(own) != 3 || len(shared) != 1 {
		t.Fatalf("scope own=%d shared=%d", len(own), len(shared))
	}

	var first *store.MemoryRevision
	for i := range all {
		if all[i].Op == store.MemoryOpCreate && all[i].UserID == "alice" {
			first, _ = revs.Get(ctxA, all[i].ID)
		}
	}
	if first == nil || strings.Contains(first.AfterContent, "SECRET") || first.BeforeHash != "" {
		t.Fatalf("create revision wrong/unredacted: %+v", first)
	}

	if other, _ := revs.List(ctxB, store.MemoryRevisionFilter{AgentID: agentA}); len(other) != 0 {
		t.Fatalf("tenant leak: %d", len(other))
	}
	if got, _ := revs.Get(ctxB, first.ID); got != nil {
		t.Fatal("cross-tenant Get must not return the revision")
	}

	if n, err := revs.PurgeOlderThan(ctxA, time.Now().Add(time.Hour)); err != nil || n != 4 {
		t.Fatalf("purge n=%d err=%v", n, err)
	}
}
