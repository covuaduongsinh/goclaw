package consolidation

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/eventbus"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// redactingEpisodicStore mimics memoryguard.GuardedEpisodicStore: it rewrites the summary in place
// during Create (callers read ep.ID back, so the guard must not copy).
type redactingEpisodicStore struct {
	*mockEpisodicStore
}

func (r *redactingEpisodicStore) Create(ctx context.Context, ep *store.EpisodicSummary) error {
	ep.Summary = strings.ReplaceAll(ep.Summary, "hunter2hunter2", "[REDACTED]")
	return r.mockEpisodicStore.Create(ctx, ep)
}

// The semantic/KG worker consumes the event payload, so it must carry the redacted summary.
func TestEpisodicWorker_EventPayloadCarriesRedactedSummary(t *testing.T) {
	inner := &mockEpisodicStore{existsByID: make(map[string]bool)}
	bus := newMockDomainEventBus()
	worker := &episodicWorker{
		store:    &redactingEpisodicStore{inner},
		registry: testRegistry(&mockProvider{chatResp: &providers.ChatResponse{Content: "x"}}),
		eventBus: bus,
	}
	err := worker.Handle(context.Background(), eventbus.DomainEvent{
		Type:     eventbus.EventSessionCompleted,
		TenantID: providers.MasterTenantID.String(),
		AgentID:  uuid.New().String(),
		UserID:   "u",
		Payload: &eventbus.SessionCompletedPayload{
			SessionKey: "s", CompactionCount: 1, MessageCount: 3, TokensUsed: 10,
			Summary: "khách đưa password hunter2hunter2 cho wifi",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bus.published) != 1 {
		t.Fatalf("published %d events", len(bus.published))
	}
	p, ok := bus.published[0].Payload.(*eventbus.EpisodicCreatedPayload)
	if !ok {
		t.Fatalf("payload type %T", bus.published[0].Payload)
	}
	if strings.Contains(p.Summary, "hunter2hunter2") {
		t.Fatalf("event payload leaked the raw summary: %q", p.Summary)
	}
}
