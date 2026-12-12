// Package runevents builds normalized, NDJSON-exportable event streams from
// persisted run timeline items and trace spans.
package runevents

import (
	"encoding/json"
	"io"
	"sort"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Event is a normalized run observability event suitable for NDJSON export.
type Event struct {
	Seq          int       `json:"seq"`
	Timestamp    time.Time `json:"timestamp"`
	RunID        string    `json:"run_id"`
	Type         string    `json:"type"`
	Status       string    `json:"status,omitempty"`
	Name         string    `json:"name,omitempty"`
	ToolName     string    `json:"tool_name,omitempty"`
	ToolCallID   string    `json:"tool_call_id,omitempty"`
	Model        string    `json:"model,omitempty"`
	Provider     string    `json:"provider,omitempty"`
	DurationMS   int       `json:"duration_ms,omitempty"`
	InputTokens  int       `json:"input_tokens,omitempty"`
	OutputTokens int       `json:"output_tokens,omitempty"`
	Preview      string    `json:"preview,omitempty"`
	Error        string    `json:"error,omitempty"`
	TraceID      string    `json:"trace_id,omitempty"`
	SpanID       string    `json:"span_id,omitempty"`
}

// BuildFromTimelineAndSpans merges run_timeline_items with trace spans into a
// deterministic, time-ordered sequence of normalized events.
func BuildFromTimelineAndSpans(runID string, items []store.RunTimelineItem, spans []store.SpanData) []Event {
	spanByID := make(map[string]store.SpanData, len(spans))
	seenSpan := make(map[string]bool, len(spans))
	for _, sp := range spans {
		spanByID[sp.ID.String()] = sp
	}

	events := make([]Event, 0, len(items)+len(spans))
	for _, it := range items {
		ev := Event{
			Timestamp:  it.CreatedAt,
			RunID:      it.RunID,
			Type:       it.ItemType,
			Status:     it.Status,
			Name:       it.Title,
			ToolName:   it.ToolName,
			ToolCallID: it.ToolCallID,
			Preview:    it.Preview,
		}
		if ev.RunID == "" {
			ev.RunID = runID
		}
		if it.TraceID != nil {
			ev.TraceID = it.TraceID.String()
		}
		if it.SpanID != nil {
			sid := it.SpanID.String()
			ev.SpanID = sid
			if sp, ok := spanByID[sid]; ok {
				seenSpan[sid] = true
				ev.DurationMS = sp.DurationMS
				ev.Model = sp.Model
				ev.Provider = sp.Provider
				ev.InputTokens = sp.InputTokens
				ev.OutputTokens = sp.OutputTokens
				if sp.Error != "" {
					ev.Error = sp.Error
				}
			}
		}
		events = append(events, ev)
	}

	// Include any spans not already linked from timeline items (e.g., llm_call spans).
	for _, sp := range spans {
		sid := sp.ID.String()
		if seenSpan[sid] {
			continue
		}
		evType := "span." + sp.SpanType
		if sp.SpanType == store.SpanTypeLLMCall {
			evType = "llm.call"
		}
		events = append(events, Event{
			Timestamp:    sp.StartTime,
			RunID:        runID,
			Type:         evType,
			Status:       sp.Status,
			Name:         sp.Name,
			ToolName:     sp.ToolName,
			ToolCallID:   sp.ToolCallID,
			Model:        sp.Model,
			Provider:     sp.Provider,
			DurationMS:   sp.DurationMS,
			InputTokens:  sp.InputTokens,
			OutputTokens: sp.OutputTokens,
			Error:        sp.Error,
			TraceID:      sp.TraceID.String(),
			SpanID:       sid,
		})
	}

	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Timestamp.Before(events[j].Timestamp)
	})
	for i := range events {
		events[i].Seq = i + 1
	}
	return events
}

// WriteNDJSON writes each event as a single compact JSON line.
func WriteNDJSON(w io.Writer, events []Event) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, ev := range events {
		if err := enc.Encode(ev); err != nil {
			return err
		}
	}
	return nil
}
