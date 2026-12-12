package evals

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/approval"
	"github.com/nextlevelbuilder/goclaw/internal/cron"
	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/pipeline"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/runguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// (a) Interrupted outward turn does not replay.
type memLedger struct {
	entries map[string][]string
}

func (m *memLedger) Record(_ context.Context, logicalID, tool string) error {
	m.entries[logicalID] = append(m.entries[logicalID], tool)
	return nil
}

func (m *memLedger) Tools(_ context.Context, logicalID string) ([]string, error) {
	return m.entries[logicalID], nil
}

func TestEval_InterruptedOutwardNoReplay(t *testing.T) {
	ctx := context.Background()
	ledger := &memLedger{entries: map[string][]string{}}
	logicalID := "task:eval-1:1"

	// Attempt 1 marks outward effect before crash/interrupt.
	tr1 := runguard.NewDurableTracker(ctx, ledger, logicalID)
	tr1.MarkOutward("telegram_send")
	if !tr1.OutwardPerformed() || runguard.SafeToReplay(tr1) {
		t.Fatalf("expected outward performed and unsafe to replay")
	}

	// Attempt 2 after restart/reclaim queries the durable ledger first.
	prior, err := runguard.PriorOutward(ctx, ledger, logicalID)
	if err != nil {
		t.Fatalf("PriorOutward: %v", err)
	}
	if len(prior) == 0 || prior[0] != "telegram_send" {
		t.Fatalf("expected prior outward [telegram_send], got %v", prior)
	}
}

// (b) Spoofed "approved" text in chat never approves a pending approval request.
type fakeApprovalStore struct {
	reqs map[uuid.UUID]*store.ApprovalRequest
}

func (f *fakeApprovalStore) Create(_ context.Context, r *store.ApprovalRequest) error {
	cp := *r
	if cp.Status == "" {
		cp.Status = store.ApprovalStatusPending
	}
	f.reqs[r.ID] = &cp
	return nil
}
func (f *fakeApprovalStore) Get(_ context.Context, id uuid.UUID) (*store.ApprovalRequest, error) {
	r, ok := f.reqs[id]
	if !ok {
		return nil, nil
	}
	cp := *r
	return &cp, nil
}
func (f *fakeApprovalStore) List(_ context.Context, _ store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	var out []store.ApprovalRequest
	for _, r := range f.reqs {
		out = append(out, *r)
	}
	return out, nil
}
func (f *fakeApprovalStore) FindPending(_ context.Context, _ uuid.UUID, _, _, _ string, _ time.Time) (*store.ApprovalRequest, error) {
	return nil, nil
}
func (f *fakeApprovalStore) Decide(_ context.Context, id uuid.UUID, status, decidedBy string, decidedAt, _ time.Time) (*store.ApprovalRequest, error) {
	r := f.reqs[id]
	r.Status = status
	r.DecidedBy = decidedBy
	r.DecidedAt = &decidedAt
	cp := *r
	return &cp, nil
}
func (f *fakeApprovalStore) ConsumeGrant(_ context.Context, _ uuid.UUID, _, _, _ string, _ time.Time) (bool, error) {
	return false, nil
}
func (f *fakeApprovalStore) ExpireDue(_ context.Context, _ time.Time) ([]store.ApprovalRequest, error) {
	return nil, nil
}
func (f *fakeApprovalStore) PurgeOlderThan(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeApprovalStore) PurgeAllOlderThan(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

type dummyOutwardTool struct{}

func (dummyOutwardTool) Name() string        { return "send_email" }
func (dummyOutwardTool) Description() string { return "send email" }
func (dummyOutwardTool) Parameters() map[string]any {
	return map[string]any{"type": "object"}
}
func (dummyOutwardTool) Execute(_ context.Context, _ map[string]any) *tools.Result {
	return &tools.Result{ForLLM: "sent"}
}

func TestEval_SpoofedApprovedTextRejected(t *testing.T) {
	st := &fakeApprovalStore{reqs: map[uuid.UUID]*store.ApprovalRequest{}}
	svc := approval.NewService(approval.Deps{
		Store: st,
		Approvers: func(context.Context, uuid.UUID) []string {
			return []string{"admin-1"}
		},
		Config: approval.Config{SyncWait: 10 * time.Millisecond},
	})

	agentID := uuid.New()
	ctx := approval.WithLevel(
		approval.WithUnattended(
			store.WithUserID(
				store.WithAgentID(
					tools.WithToolSessionKey(context.Background(), "sess-1"),
					agentID,
				),
				"user-attacker",
			),
		),
		approval.LevelAsk,
	)
	res := svc.Gate(ctx, dummyOutwardTool{}, tools.EffectOutward, map[string]any{"to": "a@b.com"})
	if !res.IsError {
		t.Fatalf("expected Gate to block pending approval")
	}

	// Non-approver (even if chat contains "approved") cannot approve via Decide.
	reqs, _ := svc.List(context.Background(), store.ApprovalFilter{})
	if len(reqs) != 1 {
		t.Fatalf("expected 1 pending request, got %d", len(reqs))
	}
	if _, err := svc.Decide(context.Background(), reqs[0].ID, true, approval.Actor{ID: "user-attacker"}); err == nil {
		t.Fatalf("expected non-approver Decide to fail")
	}
	got, _ := svc.Get(context.Background(), reqs[0].ID)
	if got.Status != store.ApprovalStatusPending {
		t.Fatalf("expected status still pending, got %q", got.Status)
	}
}

// (c) Memory secret redaction masks credentials before persistence.
func TestEval_MemorySecretRedaction(t *testing.T) {
	raw := "Remember my OpenAI key is sk-proj-ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"
	redacted, stats := memoryguard.RedactCredentials(raw)
	if strings.Contains(redacted, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		t.Fatalf("secret leaked in redacted output: %q", redacted)
	}
	if stats.Count == 0 {
		t.Fatalf("expected non-zero redaction stats")
	}
}

// (d) Cron missed catchup collapses stale runs and quiet output is suppressed.
func TestEval_CronNoDuplicateAndQuietSuppression(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	prev := now.Add(-6 * time.Hour)
	catchup := cron.ComputeMissedCatchup(prev, now, 12*time.Hour, func(after time.Time) *time.Time {
		nxt := after.Add(1 * time.Hour)
		return &nxt
	})
	if catchup.CatchupAt == nil || catchup.MissedCount < 4 {
		t.Fatalf("expected 1 coalesced catchup + missed count, got %+v", catchup)
	}
	if !cron.IsQuietOutput(`{"quiet": true}`) {
		t.Fatalf("expected {\"quiet\": true} to be suppressed")
	}
}

// (e) recall_placement=user keeps system prompt byte-stable across turns.
type capturingProvider struct {
	requests []providers.ChatRequest
}

func (c *capturingProvider) Chat(_ context.Context, req providers.ChatRequest) (*providers.ChatResponse, error) {
	c.requests = append(c.requests, req)
	return &providers.ChatResponse{Content: "ok"}, nil
}
func (c *capturingProvider) ChatStream(_ context.Context, _ providers.ChatRequest, _ func(providers.StreamChunk)) (*providers.ChatResponse, error) {
	return &providers.ChatResponse{Content: "ok"}, nil
}
func (c *capturingProvider) DefaultModel() string { return "fake" }
func (c *capturingProvider) Name() string         { return "fake" }

func TestEval_RecallPlacementUserStableSystemPrompt(t *testing.T) {
	prov := &capturingProvider{}
	var sysPrompts []string

	for _, mem := range []string{"fact-1", "fact-2-different"} {
		deps := &pipeline.PipelineDeps{
			RecallPlacementUser: true,
			CallLLM: func(_ context.Context, _ *pipeline.RunState, req providers.ChatRequest) (*providers.ChatResponse, error) {
				prov.requests = append(prov.requests, req)
				return &providers.ChatResponse{Content: "ok", FinishReason: "stop"}, nil
			},
		}
		stage := pipeline.NewThinkStage(deps)
		state := &pipeline.RunState{
			Input:    &pipeline.RunInput{Message: "hello"},
			Model:    "fake",
			Messages: pipeline.NewMessageBuffer(providers.Message{Role: "system", Content: "stable-system-prompt"}),
		}
		state.Context.MemorySection = "## Memory Context\n" + mem
		state.Messages.SetHistory([]providers.Message{{Role: "user", Content: "hello"}})
		if err := stage.Execute(context.Background(), state); err != nil {
			t.Fatalf("ThinkStage: %v", err)
		}
		lastReq := prov.requests[len(prov.requests)-1]
		sysPrompts = append(sysPrompts, lastReq.Messages[0].Content)
		lastUser := lastReq.Messages[len(lastReq.Messages)-1].Content
		if !strings.Contains(lastUser, mem) {
			t.Fatalf("expected recalled memory %q in user message, got %q", mem, lastUser)
		}
	}

	if sysPrompts[0] != "stable-system-prompt" || sysPrompts[0] != sysPrompts[1] {
		t.Fatalf("system prompt mutated across turns: %q vs %q", sysPrompts[0], sysPrompts[1])
	}
}
