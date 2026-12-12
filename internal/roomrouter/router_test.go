package roomrouter

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type memRoomStore struct {
	mu        sync.Mutex
	decisions map[string]*store.RoomDecision
}

func newMemRoomStore() *memRoomStore {
	return &memRoomStore{decisions: map[string]*store.RoomDecision{}}
}

func (m *memRoomStore) ListRooms(context.Context) ([]store.ChatRoom, error) { return nil, nil }
func (m *memRoomStore) GetRoomByTarget(context.Context, string, string, string) (*store.ChatRoom, error) {
	return nil, nil
}
func (m *memRoomStore) UpsertRoom(context.Context, *store.ChatRoom) error { return nil }
func (m *memRoomStore) DeleteRoom(context.Context, uuid.UUID) error       { return nil }
func (m *memRoomStore) ListDecisions(context.Context, int) ([]store.RoomDecision, error) {
	return nil, nil
}
func (m *memRoomStore) PurgeDecisionsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (m *memRoomStore) ClaimDecision(_ context.Context, d *store.RoomDecision) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := d.Platform + "|" + d.ChatID + "|" + d.MessageKey
	if _, exists := m.decisions[k]; exists {
		return false, nil
	}
	cp := *d
	m.decisions[k] = &cp
	return true, nil
}

func (m *memRoomStore) UpdateDecision(_ context.Context, d *store.RoomDecision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := d.Platform + "|" + d.ChatID + "|" + d.MessageKey
	if cur, ok := m.decisions[k]; ok {
		cur.DecidedAgents = append([]string(nil), d.DecidedAgents...)
		cur.Probs = d.Probs
		cur.LatencyMS = d.LatencyMS
	}
	return nil
}

func (m *memRoomStore) GetDecision(_ context.Context, platform, chatID, messageKey string) (*store.RoomDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := platform + "|" + chatID + "|" + messageKey
	if cur, ok := m.decisions[k]; ok {
		cp := *cur
		return &cp, nil
	}
	return nil, nil
}

type fakeScorer struct {
	calls atomic.Int32
	probs map[string]float64
	err   error
	delay time.Duration
}

func (f *fakeScorer) Score(ctx context.Context, _ []store.ChatRoomMember, _ string) (map[string]float64, error) {
	f.calls.Add(1)
	if f.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.delay):
		}
	}
	return f.probs, f.err
}

func TestRouter_CoordinatesSingleScorerCallAcrossInstances(t *testing.T) {
	st := newMemRoomStore()
	sc := &fakeScorer{probs: map[string]float64{"hoc-vu": 0.92, "ke-toan": 0.15}}
	r := New(st, sc)

	room := &store.ChatRoom{
		Mode:          store.RoomModeAuto,
		MaxResponders: 1,
		FallbackAgent: "chung",
		Members: []store.ChatRoomMember{
			{AgentID: "hoc-vu", BotUsername: "HocVuBot"},
			{AgentID: "ke-toan", BotUsername: "KeToanBot"},
		},
	}
	msg := IncomingMessage{Platform: "telegram", ChatID: "-1001", MessageKey: "42", Text: "Lich hoc thu 7?"}

	var wg sync.WaitGroup
	results := make([]Result, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = r.ShouldRespond(context.Background(), room, msg)
		}(i)
	}
	wg.Wait()

	if sc.calls.Load() != 1 {
		t.Fatalf("expected exactly 1 scorer call, got %d", sc.calls.Load())
	}
	for i, res := range results {
		if res.FallbackFixed || len(res.DecidedAgents) != 1 || res.DecidedAgents[0] != "hoc-vu" {
			t.Fatalf("instance %d got %+v, want [hoc-vu]", i, res)
		}
	}
}

func TestRouter_AntiLoopAndTimeoutFallback(t *testing.T) {
	st := newMemRoomStore()
	sc := &fakeScorer{err: errors.New("boom")}
	r := New(st, sc)
	r.scoreTimeout = 50 * time.Millisecond

	room := &store.ChatRoom{
		Mode:    store.RoomModeAuto,
		Members: []store.ChatRoomMember{{AgentID: "hoc-vu", BotUsername: "HocVuBot"}},
	}

	// Peer bot message → ignored
	loopRes := r.ShouldRespond(context.Background(), room, IncomingMessage{
		Platform: "telegram", ChatID: "-1001", MessageKey: "43",
		SenderIsBot: true, SenderUsername: "HocVuBot", Text: "Da gui",
	})
	if !loopRes.PeerBotLoop || len(loopRes.DecidedAgents) != 0 {
		t.Fatalf("expected PeerBotLoop, got %+v", loopRes)
	}

	// Scorer error → fallback to fixed
	errRes := r.ShouldRespond(context.Background(), room, IncomingMessage{
		Platform: "telegram", ChatID: "-1001", MessageKey: "44", Text: "Hello",
	})
	if !errRes.FallbackFixed {
		t.Fatalf("expected FallbackFixed on scorer error, got %+v", errRes)
	}
}
