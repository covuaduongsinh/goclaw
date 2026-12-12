//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestSQLiteApprovalStore_LifecycleAndIsolation(t *testing.T) {
	db := openTestDB(t)
	if err := EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	tenantA, tenantB, agent := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{tenantA, tenantB} {
		if _, err := db.Exec(`INSERT INTO tenants (id, name, slug, status) VALUES (?, ?, ?, ?)`, id.String(), "T", "t-"+id.String()[:8], "active"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO agents (id, agent_key, display_name, owner_id, model, tenant_id) VALUES (?, ?, ?, ?, ?, ?)`, agent.String(), "a", "A", "o", "m", tenantA.String()); err != nil {
		t.Fatal(err)
	}
	ctxA := store.WithTenantID(context.Background(), tenantA)
	ctxB := store.WithTenantID(context.Background(), tenantB)
	s := NewSQLiteApprovalStore(db)
	now := time.Now().UTC()

	req := &store.ApprovalRequest{AgentID: agent, SessionKey: "s1", ToolName: "message", EffectClass: "outward",
		ArgsHash: "h1", PayloadRedacted: `{"text":"hi"}`, ExpiresAt: now.Add(time.Hour)}
	if err := s.Create(ctxA, req); err != nil {
		t.Fatal(err)
	}
	if p, err := s.FindPending(ctxA, agent, "s1", "message", "h1", now); err != nil || p == nil || p.ID != req.ID {
		t.Fatalf("FindPending = %v, %v", p, err)
	}
	// Another tenant cannot see or decide it.
	if _, err := s.Get(ctxB, req.ID); err == nil {
		t.Fatal("tenant B must not read tenant A's request")
	}
	if _, err := s.Decide(ctxB, req.ID, store.ApprovalStatusApproved, "mallory", now, now.Add(time.Hour)); !errors.Is(err, store.ErrApprovalNotPending) {
		t.Fatalf("cross-tenant decide = %v, want ErrApprovalNotPending", err)
	}
	// No grant before approval.
	if ok, _ := s.ConsumeGrant(ctxA, agent, "s1", "message", "h1", now); ok {
		t.Fatal("pending request must not be consumable")
	}
	got, err := s.Decide(ctxA, req.ID, store.ApprovalStatusApproved, "admin", now, now.Add(time.Hour))
	if err != nil || got.Status != store.ApprovalStatusApproved || got.DecidedBy != "admin" {
		t.Fatalf("Decide = %+v, %v", got, err)
	}
	// Second decision loses the compare-and-set.
	if _, err := s.Decide(ctxA, req.ID, store.ApprovalStatusDenied, "other", now, now); !errors.Is(err, store.ErrApprovalNotPending) {
		t.Fatalf("double decide = %v", err)
	}
	// Grant is bound to the exact call and usable exactly once.
	if ok, _ := s.ConsumeGrant(ctxA, agent, "s1", "message", "OTHER", now); ok {
		t.Fatal("grant must not match a different args hash")
	}
	if ok, err := s.ConsumeGrant(ctxA, agent, "s1", "message", "h1", now); err != nil || !ok {
		t.Fatalf("first consume = %v, %v", ok, err)
	}
	if ok, _ := s.ConsumeGrant(ctxA, agent, "s1", "message", "h1", now); ok {
		t.Fatal("grant must be single-use")
	}
}

func TestSQLiteApprovalStore_ExpiryAndPurge(t *testing.T) {
	db := openTestDB(t)
	if err := EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	tenant, agent := uuid.New(), uuid.New()
	if _, err := db.Exec(`INSERT INTO tenants (id, name, slug, status) VALUES (?, ?, ?, ?)`, tenant.String(), "T", "t-x", "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO agents (id, agent_key, display_name, owner_id, model, tenant_id) VALUES (?, ?, ?, ?, ?, ?)`, agent.String(), "a", "A", "o", "m", tenant.String()); err != nil {
		t.Fatal(err)
	}
	ctx := store.WithTenantID(context.Background(), tenant)
	s := NewSQLiteApprovalStore(db)
	now := time.Now().UTC()
	old := &store.ApprovalRequest{AgentID: agent, ToolName: "exec", EffectClass: "exec", ArgsHash: "a", ExpiresAt: now.Add(-time.Minute), CreatedAt: now.Add(-48 * time.Hour)}
	fresh := &store.ApprovalRequest{AgentID: agent, ToolName: "exec", EffectClass: "exec", ArgsHash: "b", ExpiresAt: now.Add(time.Hour)}
	for _, r := range []*store.ApprovalRequest{old, fresh} {
		if err := s.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// An expired request cannot be approved.
	if _, err := s.Decide(ctx, old.ID, store.ApprovalStatusApproved, "admin", now, now.Add(time.Hour)); !errors.Is(err, store.ErrApprovalNotPending) {
		t.Fatalf("approving expired = %v", err)
	}
	exp, err := s.ExpireDue(context.Background(), now)
	if err != nil || len(exp) != 1 || exp[0].ID != old.ID || exp[0].Status != store.ApprovalStatusExpired {
		t.Fatalf("ExpireDue = %+v, %v", exp, err)
	}
	pend, _ := s.List(ctx, store.ApprovalFilter{Status: store.ApprovalStatusPending})
	if len(pend) != 1 || pend[0].ID != fresh.ID {
		t.Fatalf("pending list = %+v", pend)
	}
	n, err := s.PurgeOlderThan(ctx, now.Add(-24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
}
