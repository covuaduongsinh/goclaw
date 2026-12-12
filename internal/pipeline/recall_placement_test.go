package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

func recallDeps(placementUser bool, capture *providers.ChatRequest) *PipelineDeps {
	return &PipelineDeps{
		RecallPlacementUser: placementUser,
		TokenCounter:        finalRequestBudgetCounter{},
		Config:              PipelineConfig{ContextWindow: 100000, MaxTokens: 10, Compaction: &config.CompactionConfig{MaxRequestShare: 0.85}},
		CallLLM: func(_ context.Context, _ *RunState, req providers.ChatRequest) (*providers.ChatResponse, error) {
			if capture != nil {
				*capture = req
			}
			return &providers.ChatResponse{Content: "ok", FinishReason: "stop"}, nil
		},
	}
}

// With recall_placement=user the memory block rides on the current user message of the outgoing
// request only: the system prompt stays byte-identical between turns whose memory differs, and the
// stored history is never mutated.
func TestRecallPlacementUser_BlockOnCurrentUserMessageSystemStable(t *testing.T) {
	t.Parallel()
	var req providers.ChatRequest
	run := func(memory string) providers.ChatRequest {
		stage := NewThinkStage(recallDeps(true, &req))
		state := defaultState()
		state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys"})
		state.Context.MemorySection = memory
		state.Messages.SetHistory([]providers.Message{
			{Role: "user", Content: "old question"},
			{Role: "assistant", Content: "old answer"},
			{Role: "user", Content: "hello"},
		})
		if err := stage.Execute(context.Background(), state); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if got := state.Messages.History()[2].Content; got != "hello" {
			t.Fatalf("stored history mutated: %q", got)
		}
		return req
	}
	a := run("## Memory Context\nfact A")
	b := run("## Memory Context\nfact B — different")
	if a.Messages[0].Content != "sys" || b.Messages[0].Content != "sys" {
		t.Fatalf("system prompt must not carry memory: %q / %q", a.Messages[0].Content, b.Messages[0].Content)
	}
	last := a.Messages[len(a.Messages)-1]
	if !strings.HasPrefix(last.Content, "<memory_context>\n## Memory Context\nfact A\n</memory_context>") || !strings.HasSuffix(last.Content, "hello") {
		t.Fatalf("current user message = %q", last.Content)
	}
	if strings.Contains(a.Messages[1].Content, "memory_context") {
		t.Fatalf("older user message must be untouched: %q", a.Messages[1].Content)
	}
}

func TestRecallPlacementSystem_DefaultUnchanged(t *testing.T) {
	t.Parallel()
	var req providers.ChatRequest
	stage := NewThinkStage(recallDeps(false, &req))
	state := defaultState()
	state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys\n\n## Memory Context\nfact"})
	state.Context.MemorySection = "## Memory Context\nfact"
	state.Messages.SetHistory([]providers.Message{{Role: "user", Content: "hello"}})
	if err := stage.Execute(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if req.Messages[len(req.Messages)-1].Content != "hello" {
		t.Fatalf("user message must be untouched in system mode: %q", req.Messages[len(req.Messages)-1].Content)
	}
}

// The final-request guard must still be able to drop the block when the budget is tight.
func TestRecallPlacementUser_GuardShrinksMemoryBlock(t *testing.T) {
	t.Parallel()
	var req providers.ChatRequest
	deps := recallDeps(true, &req)
	deps.Config = PipelineConfig{ContextWindow: 100, MaxTokens: 10, Compaction: &config.CompactionConfig{MaxRequestShare: 0.85}}
	stage := NewThinkStage(deps)
	state := defaultState()
	state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys"})
	state.Context.MemorySection = strings.Repeat("m", 80)
	state.Messages.SetHistory([]providers.Message{{Role: "user", Content: "short"}})
	if err := stage.Execute(context.Background(), state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := req.Messages[len(req.Messages)-1].Content; got != "short" {
		t.Fatalf("memory block should be shrunk away, got %q", got)
	}
	if state.Context.MemorySection != "" {
		t.Fatal("MemorySection should be cleared after shrink")
	}
}

func TestContextStage_UserPlacementKeepsSystemUntouched(t *testing.T) {
	t.Parallel()
	for _, userPlacement := range []bool{false, true} {
		deps := &PipelineDeps{
			RecallPlacementUser: userPlacement,
			AutoInject: func(context.Context, string, string, string) (string, error) {
				return "## Memory Context\nfact", nil
			},
		}
		state := defaultState()
		state.Input.Message = "hi"
		state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys"})
		if err := NewContextStage(deps).Execute(context.Background(), state); err != nil {
			t.Fatal(err)
		}
		sys := state.Messages.System().Content
		if state.Context.MemorySection == "" {
			t.Fatal("MemorySection must be recorded in both modes")
		}
		if userPlacement && sys != "sys" {
			t.Fatalf("user placement must not touch system: %q", sys)
		}
		if !userPlacement && !strings.Contains(sys, "fact") {
			t.Fatalf("system placement must append memory: %q", sys)
		}
	}
}

// After a checkpoint flush, system hints (role=user) land in history after the real turn; the
// block must stay on the incoming user message, not jump to the hint.
func TestRecallPlacementUser_AnchorSurvivesFlushedHints(t *testing.T) {
	t.Parallel()
	var req providers.ChatRequest
	stage := NewThinkStage(recallDeps(true, &req))
	state := defaultState()
	state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys"})
	state.Context.MemorySection = "## Memory Context\nfact"
	state.Context.RecallAnchor = "hello"
	state.Messages.SetHistory([]providers.Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "calling tool"},
		{Role: "user", Content: "[System] You have used 70% of your iterations"},
	})
	if err := stage.Execute(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if got := req.Messages[1].Content; !strings.HasPrefix(got, "<memory_context>") || !strings.HasSuffix(got, "hello") {
		t.Fatalf("block must stay on the incoming turn: %q", got)
	}
	if got := req.Messages[3].Content; strings.Contains(got, "memory_context") {
		t.Fatalf("hint must not carry the block: %q", got)
	}
}

// The prune step must reserve room for the block, otherwise it under-prunes and forces a
// (persisted) compaction.
func TestRecallPlacementUser_PruneBudgetReservesBlock(t *testing.T) {
	t.Parallel()
	block := strings.Repeat("m", 40)
	budgetFor := func(userPlacement bool) int {
		got := -1
		deps := recallDeps(userPlacement, nil)
		deps.Config = PipelineConfig{ContextWindow: 1000, MaxTokens: 10, Compaction: &config.CompactionConfig{MaxRequestShare: 0.85}}
		deps.PruneMessages = func(msgs []providers.Message, budget int) ([]providers.Message, PruneStats) {
			got = budget
			return msgs, PruneStats{}
		}
		stage := NewThinkStage(deps)
		state := defaultState()
		state.Messages.SetSystem(providers.Message{Role: "system", Content: "sys"})
		state.Context.MemorySection = block
		state.Messages.SetHistory([]providers.Message{{Role: "user", Content: "hello"}})
		stage.pruneForFinalRequestBudget(state, FinalRequestEstimate{CompactTargetTokens: 500})
		return got
	}
	withBlock, without := budgetFor(true), budgetFor(false)
	if withBlock >= without {
		t.Fatalf("prune budget must shrink by the block size in user placement: user=%d system=%d", withBlock, without)
	}
}
