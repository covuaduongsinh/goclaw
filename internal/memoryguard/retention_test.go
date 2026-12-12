package memoryguard

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type purgeRevs struct {
	store.MemoryRevisionStore
	calls map[uuid.UUID]time.Time
}

func (p *purgeRevs) PurgeOlderThan(ctx context.Context, c time.Time) (int64, error) {
	p.calls[store.TenantIDFromContext(ctx)] = c
	return 2, nil
}

type tenantList struct {
	store.TenantStore
	ids []uuid.UUID
}

func (t *tenantList) ListTenants(context.Context) ([]store.TenantData, error) {
	var out []store.TenantData
	for _, id := range t.ids {
		out = append(out, store.TenantData{ID: id})
	}
	return out, nil
}

func TestPurgeRevisions(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	p := &purgeRevs{calls: map[uuid.UUID]time.Time{}}
	tn := &tenantList{ids: []uuid.UUID{a, b}}
	if n := PurgeRevisions(context.Background(), p, tn, 0, now); n != 4 {
		t.Fatalf("deleted %d", n)
	}
	want := now.AddDate(0, 0, -DefaultRevisionRetentionDays)
	if !p.calls[a].Equal(want) || !p.calls[b].Equal(want) {
		t.Fatalf("per-tenant cutoff wrong: %v", p.calls)
	}
	p.calls = map[uuid.UUID]time.Time{}
	if n := PurgeRevisions(context.Background(), p, tn, -1, now); n != 0 || len(p.calls) != 0 {
		t.Fatal("negative days must disable purging")
	}
}
