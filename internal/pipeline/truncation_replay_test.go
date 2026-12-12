package pipeline

import (
	"context"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

// A truncated/malformed tool-call response is retried next iteration. ToolStage reads
// LastResponse in the same iteration, so it must be cleared — otherwise complete sibling calls of
// the broken batch (e.g. an outward "message") run now and again after the model re-emits them.
func TestThinkStage_TruncationRetryDoesNotLeaveToolCallsForToolStage(t *testing.T) {
	t.Parallel()
	cases := map[string]*providers.ChatResponse{
		"length": {
			FinishReason: "length",
			ToolCalls:    []providers.ToolCall{{ID: "1", Name: "message", Arguments: map[string]any{"text": "hi"}}, {ID: "2", Name: "write_file"}},
		},
		"parse_error": {
			FinishReason: "tool_calls",
			ToolCalls:    []providers.ToolCall{{ID: "1", Name: "message", Arguments: map[string]any{"text": "hi"}}, {ID: "2", Name: "write_file", ParseError: "unexpected end of JSON"}},
		},
	}
	for name, resp := range cases {
		t.Run(name, func(t *testing.T) {
			deps := recallDeps(false, nil)
			deps.CallLLM = func(context.Context, *RunState, providers.ChatRequest) (*providers.ChatResponse, error) { return resp, nil }
			state := defaultState()
			state.Messages.SetHistory([]providers.Message{{Role: "user", Content: "go"}})
			if err := NewThinkStage(deps).Execute(context.Background(), state); err != nil {
				t.Fatal(err)
			}
			if state.Think.LastResponse != nil {
				t.Fatalf("LastResponse must be cleared on a truncation retry, still has %d tool calls", len(state.Think.LastResponse.ToolCalls))
			}
			if state.Think.TruncRetries != 1 {
				t.Fatalf("TruncRetries = %d", state.Think.TruncRetries)
			}
		})
	}
}
