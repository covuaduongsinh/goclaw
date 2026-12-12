//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

func guardedStores(t *testing.T, maxChars int) (*store.Stores, *pg.PGMemoryStore, *pg.PGEpisodicStore) {
	t.Helper()
	db := testDB(t)
	pg.InitSqlx(db)
	mem := newMemoryStore(db)
	ep := pg.NewPGEpisodicStore(db)
	s := &store.Stores{Memory: mem, Episodic: ep}
	memoryguard.Wrap(s, memoryguard.Options{MaxChars: func() int { return maxChars }})
	return s, mem, ep
}

// Every memory write path ends in PutDocument on the shared store, so exercising the paths that
// exist in the repo against a guarded store proves the choke point (tool interceptor + direct
// store writers used by flush / dreaming / HTTP / MCP / import).
func TestMemoryGuard_RedactsAcrossWritePaths(t *testing.T) {
	db := testDB(t)
	tenantID, agentID := seedTenantAgent(t, db)
	ctx := tenantCtx(tenantID)
	s, rawMem, _ := guardedStores(t, 20000)
	aid := agentID.String()
	secret := "Matkhau@2026"

	// 1. Direct store write (memory flush, dreaming, HTTP handler, MCP CRUD, agent import).
	if err := s.Memory.PutDocument(ctx, aid, "", "memory/direct.md", "mật khẩu: "+secret+" SĐT 0912345678"); err != nil {
		t.Fatal(err)
	}

	// 2. Tool path: MemoryInterceptor.WriteFile on top of the guarded store.
	mi := tools.NewMemoryInterceptor(s.Memory, "/workspace")
	tctx := store.WithUserID(store.WithAgentID(ctx, agentID), "")
	if _, err := mi.WriteFile(tctx, "memory/tool.md", "password: "+secret+"xx", false); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"memory/direct.md", "memory/tool.md"} {
		got, err := rawMem.GetDocument(ctx, aid, "", p) // read from the UNWRAPPED store = what is in the DB
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if strings.Contains(got, secret) {
			t.Errorf("%s stored a credential: %q", p, got)
		}
	}
	got, _ := rawMem.GetDocument(ctx, aid, "", "memory/direct.md")
	if !strings.Contains(got, "0912345678") {
		t.Errorf("business data must survive: %q", got)
	}
}

func TestMemoryGuard_BudgetArchivesToArchiveMd(t *testing.T) {
	db := testDB(t)
	tenantID, agentID := seedTenantAgent(t, db)
	ctx := tenantCtx(tenantID)
	s, rawMem, _ := guardedStores(t, 260)
	aid := agentID.String()

	line := func(tag string) string { return "- " + tag + " " + strings.Repeat("x", 100) }
	if err := s.Memory.PutDocument(ctx, aid, "", "MEMORY.md", line("AAA")+"\n\n"+line("BBB")); err != nil {
		t.Fatal(err)
	}
	if err := s.Memory.PutDocument(ctx, aid, "", "MEMORY.md", line("AAA")+"\n\n"+line("BBB")+"\n\n"+line("CCC")); err != nil {
		t.Fatal(err)
	}

	main, _ := rawMem.GetDocument(ctx, aid, "", "MEMORY.md")
	if len(main) > 260 || strings.Contains(main, "AAA") || !strings.Contains(main, "CCC") {
		t.Fatalf("MEMORY.md (len %d) = %q", len(main), main)
	}
	archive, err := rawMem.GetDocument(ctx, aid, "", memoryguard.ArchivePath)
	if err != nil || !strings.Contains(archive, "AAA") {
		t.Fatalf("archive err=%v content=%q", err, archive)
	}
}

func TestMemoryGuard_EpisodicRedactedAndScrubUpdateIsTenantScoped(t *testing.T) {
	db := testDB(t)
	tenantA, agentA := seedTenantAgent(t, db)
	tenantB, _ := seedTenantAgent(t, db)
	ctxA, ctxB := tenantCtx(tenantA), tenantCtx(tenantB)
	s, _, rawEp := guardedStores(t, 20000)

	ep := &store.EpisodicSummary{
		TenantID: tenantA, AgentID: agentA, UserID: "u-" + uuid.NewString()[:8],
		SessionKey: "s1", Summary: "khách đưa api_key=zzzzzzzz9999 và SĐT 0912345678",
		SourceType: "session", SourceID: "src-" + uuid.NewString()[:8],
	}
	if err := s.Episodic.Create(ctxA, ep); err != nil {
		t.Fatal(err)
	}
	got, err := rawEp.Get(ctxA, ep.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Summary, "zzzzzzzz9999") || !strings.Contains(got.Summary, "0912345678") {
		t.Fatalf("summary = %q", got.Summary)
	}

	// Tenant B must not be able to rewrite tenant A's summary.
	if err := rawEp.UpdateText(ctxB, ep.ID.String(), "pwned", "pwned", nil); err == nil {
		t.Fatal("cross-tenant UpdateText must fail")
	}
	if err := rawEp.UpdateText(ctxA, ep.ID.String(), "đã làm sạch", "đã làm sạch", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	got, _ = rawEp.Get(ctxA, ep.ID.String())
	if got.Summary != "đã làm sạch" {
		t.Fatalf("summary after UpdateText = %q", got.Summary)
	}
}
