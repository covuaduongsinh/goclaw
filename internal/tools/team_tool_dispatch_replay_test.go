package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/runguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type memLedger struct {
	entries map[string][]string
}

func (m *memLedger) Record(_ context.Context, logicalID, toolName string) error {
	if m.entries == nil {
		m.entries = map[string][]string{}
	}
	m.entries[logicalID] = append(m.entries[logicalID], toolName)
	return nil
}

func (m *memLedger) Tools(_ context.Context, logicalID string) ([]string, error) {
	return m.entries[logicalID], nil
}

type replayMockBackend struct {
	*mockBackend
	ledger runguard.Ledger
}

func (b *replayMockBackend) RunEffects() runguard.Ledger { return b.ledger }

func TestDispatchTaskToAgent_BlocksReplayAfterOutward(t *testing.T) {
	mb, _, _, memberID, ctx := newTestTeamSetup()
	taskID := makeTask(mb, testTeamID, memberID, store.TeamTaskStatusPending)
	mb.taskStore.mu.Lock()
	task := mb.taskStore.tasks[taskID]
	task.Metadata = map[string]any{"dispatch_count": float64(1)}
	mb.taskStore.mu.Unlock()

	msgBus := bus.New()
	mgr := NewTeamToolManager(mb.taskStore, nil, msgBus, t.TempDir())
	ledger := &memLedger{}
	_ = ledger.Record(ctx, "task:"+taskID.String()+":1", "message")
	mgr.SetRunEffects(ledger)

	mgr.dispatchTaskToAgent(ctx, task, mb.taskStore.team, memberID)

	mb.taskStore.mu.Lock()
	gotStatus := mb.taskStore.tasks[taskID].Status
	gotResult := mb.taskStore.tasks[taskID].Result
	mb.taskStore.mu.Unlock()

	if gotStatus != store.TeamTaskStatusFailed {
		t.Fatalf("status = %q, want failed", gotStatus)
	}
	if gotResult == nil || !strings.Contains(*gotResult, "message") {
		t.Fatalf("result = %v, want outward tool name", gotResult)
	}
	consumeCtx, cancel := context.WithTimeout(ctx, 0)
	defer cancel()
	if _, ok := msgBus.ConsumeInbound(consumeCtx); ok {
		t.Fatal("expected no inbound message to be published when replay is blocked")
	}
}

func TestTeamTasksRetry_BlocksReplayAfterOutward(t *testing.T) {
	mb, _, leadID, memberID, ctx := newTestTeamSetup()
	taskID := makeTask(mb, testTeamID, memberID, store.TeamTaskStatusFailed)
	mb.taskStore.mu.Lock()
	mb.taskStore.tasks[taskID].Metadata = map[string]any{"dispatch_count": float64(1)}
	mb.taskStore.mu.Unlock()

	ledger := &memLedger{}
	_ = ledger.Record(ctx, "task:"+taskID.String()+":1", "message")
	rmb := &replayMockBackend{mockBackend: mb, ledger: ledger}

	tool := NewTeamTasksTool(rmb, FullTeamPolicy{})
	leadCtx := store.WithAgentID(ctx, leadID)
	res := tool.Execute(leadCtx, map[string]any{"action": "retry", "task_id": taskID.String()})
	if !res.IsError || !strings.Contains(res.ForLLM, "message") {
		t.Fatalf("expected error mentioning outward tool, got: isError=%v %s", res.IsError, res.ForLLM)
	}
	mb.taskStore.mu.Lock()
	gotStatus := mb.taskStore.tasks[taskID].Status
	mb.taskStore.mu.Unlock()
	if gotStatus != store.TeamTaskStatusFailed {
		t.Fatalf("status = %q, want failed (unchanged)", gotStatus)
	}
}
