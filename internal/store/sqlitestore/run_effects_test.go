//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestSQLiteRunEffects_RecordReadIsolatePurge(t *testing.T) {
	db := openTestDB(t)
	if err := EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	a, b := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{a, b} {
		if _, err := db.Exec(`INSERT INTO tenants (id, name, slug, status) VALUES (?, ?, ?, ?)`, id.String(), "T", "t-"+id.String()[:8], "active"); err != nil {
			t.Fatal(err)
		}
	}
	ctxA, ctxB := store.WithTenantID(context.Background(), a), store.WithTenantID(context.Background(), b)
	s := NewSQLiteRunEffectStore(db)
	if err := s.Record(ctxA, "webhook:1", "message"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Tools(ctxA, "webhook:1"); len(got) != 1 || got[0] != "message" {
		t.Fatalf("tools = %v", got)
	}
	if got, _ := s.Tools(ctxB, "webhook:1"); len(got) != 0 {
		t.Fatal("another tenant must not see the ledger entry")
	}
	if n, err := s.PurgeAllOlderThan(context.Background(), time.Now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
}
