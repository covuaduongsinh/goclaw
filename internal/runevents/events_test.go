package runevents

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestBuildFromTimelineAndSpans_AndWriteNDJSON(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	traceID := uuid.New()
	spanLLM := uuid.New()
	spanTool := uuid.New()

	items := []store.RunTimelineItem{
		{
			RunID:     "run-1",
			ItemType:  store.RunTimelineItemTypeRunStatus,
			Status:    store.RunTimelineStatusStarted,
			CreatedAt: t0,
		},
		{
			RunID:      "run-1",
			ItemType:   store.RunTimelineItemTypeToolCall,
			ToolName:   "read_file",
			ToolCallID: "tc-1",
			TraceID:    &traceID,
			SpanID:     &spanTool,
			CreatedAt:  t0.Add(2 * time.Second),
		},
	}
	spans := []store.SpanData{
		{
			ID:           spanLLM,
			TraceID:      traceID,
			SpanType:     store.SpanTypeLLMCall,
			Model:        "gpt-5",
			Provider:     "openai",
			InputTokens:  100,
			OutputTokens: 20,
			DurationMS:   450,
			Status:       store.SpanStatusCompleted,
			StartTime:    t0.Add(1 * time.Second),
		},
		{
			ID:         spanTool,
			TraceID:    traceID,
			SpanType:   store.SpanTypeToolCall,
			ToolName:   "read_file",
			DurationMS: 12,
			Status:     store.SpanStatusCompleted,
			StartTime:  t0.Add(2 * time.Second),
		},
	}

	events := BuildFromTimelineAndSpans("run-1", items, spans)
	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}
	if events[0].Type != "run.status" || events[1].Type != "llm.call" || events[2].Type != "tool.call" {
		t.Fatalf("unexpected order/types: %+v", events)
	}
	if events[2].DurationMS != 12 {
		t.Fatalf("expected enriched tool duration 12ms, got %d", events[2].DurationMS)
	}

	var buf bytes.Buffer
	if err := WriteNDJSON(&buf, events); err != nil {
		t.Fatalf("WriteNDJSON: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 NDJSON lines, got %d", len(lines))
	}
	var parsed Event
	if err := json.Unmarshal([]byte(lines[1]), &parsed); err != nil {
		t.Fatalf("unmarshal line 2: %v", err)
	}
	if parsed.Seq != 2 || parsed.InputTokens != 100 {
		t.Fatalf("unexpected line 2 event: %+v", parsed)
	}
}
