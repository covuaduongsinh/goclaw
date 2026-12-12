package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type mockRunTimelineStore struct {
	items []store.RunTimelineItem
}

func (m *mockRunTimelineStore) AppendRunTimelineItem(ctx context.Context, item *store.RunTimelineItem) error {
	return nil
}
func (m *mockRunTimelineStore) ListRunTimelineItems(ctx context.Context, opts store.RunTimelineListOpts) ([]store.RunTimelineItem, error) {
	return m.items, nil
}
func (m *mockRunTimelineStore) RecoverInterruptedRuns(ctx context.Context) (int64, error) {
	return 0, nil
}

func TestTracesHandler_RunEventsNDJSON(t *testing.T) {
	traceID := uuid.New()
	rt := &mockRunTimelineStore{
		items: []store.RunTimelineItem{
			{
				RunID:     "run-abc",
				UserID:    "u1",
				ItemType:  store.RunTimelineItemTypeRunStatus,
				Status:    store.RunTimelineStatusStarted,
				TraceID:   &traceID,
				CreatedAt: time.Now().UTC(),
			},
		},
	}
	h := NewTracesHandler(nil, rt)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/v1/runs/run-abc/events.ndjson", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/x-ndjson") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `"run_id":"run-abc"`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}
