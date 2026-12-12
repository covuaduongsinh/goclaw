package webhooks

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/runguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type fakeLedger struct {
	mu   sync.Mutex
	rows map[string][]string
}

func (f *fakeLedger) Record(_ context.Context, id, tool string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows = map[string][]string{}
	}
	f.rows[id] = append(f.rows[id], tool)
	return nil
}
func (f *fakeLedger) Tools(_ context.Context, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[id], nil
}

// A reclaimed webhook call whose earlier attempt already sent a message must not run the agent
// again (nil router would panic if it did).
func TestRunOrBlockReplay_ReclaimedCallAfterOutwardIsInterrupted(t *testing.T) {
	call := &store.WebhookCallData{ID: uuid.New()}
	l := &fakeLedger{}
	_ = l.Record(context.Background(), "webhook:"+call.ID.String(), "message")
	w := &WebhookWorker{effects: l}
	_, _, _, err := w.runOrBlockReplay(context.Background(), call, asyncPayload{}, "lease")
	if !errors.Is(err, runguard.ErrInterrupted) {
		t.Fatalf("want ErrInterrupted, got %v", err)
	}
}
