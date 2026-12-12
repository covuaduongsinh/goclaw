package approval

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// memStore is an in-memory store.ApprovalStore with the same CAS semantics as the SQL stores.
type memStore struct {
	mu   sync.Mutex
	rows map[uuid.UUID]*store.ApprovalRequest
}

func newMemStore() *memStore { return &memStore{rows: map[uuid.UUID]*store.ApprovalRequest{}} }

func (m *memStore) Create(ctx context.Context, r *store.ApprovalRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}
	r.TenantID = store.TenantIDFromContext(ctx)
	r.Status = store.ApprovalStatusPending
	c := *r
	m.rows[r.ID] = &c
	return nil
}
func (m *memStore) Get(ctx context.Context, id uuid.UUID) (*store.ApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok || r.TenantID != store.TenantIDFromContext(ctx) {
		return nil, sql.ErrNoRows
	}
	c := *r
	return &c, nil
}
func (m *memStore) List(ctx context.Context, f store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.ApprovalRequest
	for _, r := range m.rows {
		if r.TenantID == store.TenantIDFromContext(ctx) && (f.Status == "" || r.Status == f.Status) {
			out = append(out, *r)
		}
	}
	return out, nil
}
func (m *memStore) FindPending(ctx context.Context, a uuid.UUID, sk, tn, h string, now time.Time) (*store.ApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.TenantID == store.TenantIDFromContext(ctx) && r.AgentID == a && r.SessionKey == sk && r.ToolName == tn &&
			r.ArgsHash == h && r.Status == store.ApprovalStatusPending && r.ExpiresAt.After(now) {
			c := *r
			return &c, nil
		}
	}
	return nil, nil
}
func (m *memStore) Decide(ctx context.Context, id uuid.UUID, st, by string, now, until time.Time) (*store.ApprovalRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok || r.TenantID != store.TenantIDFromContext(ctx) || r.Status != store.ApprovalStatusPending || !r.ExpiresAt.After(now) {
		return nil, store.ErrApprovalNotPending
	}
	r.Status, r.DecidedBy = st, by
	if st == store.ApprovalStatusApproved {
		r.ExpiresAt = until
	}
	c := *r
	return &c, nil
}
func (m *memStore) ConsumeGrant(ctx context.Context, a uuid.UUID, sk, tn, h string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.TenantID == store.TenantIDFromContext(ctx) && r.AgentID == a && r.SessionKey == sk && r.ToolName == tn &&
			r.ArgsHash == h && r.Status == store.ApprovalStatusApproved && r.ConsumedAt == nil && r.ExpiresAt.After(now) {
			r.ConsumedAt = &now
			return true, nil
		}
	}
	return false, nil
}
func (m *memStore) ExpireDue(context.Context, time.Time) ([]store.ApprovalRequest, error) {
	return nil, nil
}
func (m *memStore) PurgeAllOlderThan(context.Context, time.Time) (int64, error) { return 0, nil }
func (m *memStore) PurgeOlderThan(context.Context, time.Time) (int64, error) { return 0, nil }

type fakeTool struct{ name string }

func (f fakeTool) Name() string               { return f.name }
func (f fakeTool) Description() string        { return "" }
func (f fakeTool) Parameters() map[string]any { return nil }
func (f fakeTool) Execute(context.Context, map[string]any) *tools.Result {
	return tools.NewResult("ok")
}

var (
	tenant = uuid.New()
	agent  = uuid.New()
)

func runCtx(level Level) context.Context {
	ctx := store.WithTenantID(context.Background(), tenant)
	ctx = store.WithAgentID(ctx, agent)
	ctx = tools.WithToolSessionKey(ctx, "sess-1")
	return WithLevel(WithUnattended(ctx), level)
}

func newSvc(st store.ApprovalStore, mod func(*Deps)) *Service {
	d := Deps{Store: st, Approvers: func(context.Context, uuid.UUID) []string { return []string{"boss"} },
		Config: Config{SyncWait: 50 * time.Millisecond}}
	if mod != nil {
		mod(&d)
	}
	return NewService(d)
}

func TestGate_FullLevelNeverAsks(t *testing.T) {
	st := newMemStore()
	if res := newSvc(st, nil).Gate(runCtx(LevelFull), fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1}); res != nil {
		t.Fatalf("full level must proceed, got %+v", res)
	}
	if len(st.rows) != 0 {
		t.Fatal("full level must not create requests")
	}
}

func TestGate_BlocksPersistsAndDedupes(t *testing.T) {
	st := newMemStore()
	svc := newSvc(st, nil)
	args := map[string]any{"text": "hi", "token": "sk-abcdefghijklmnopqrstuvwxyz123456"}
	for range 2 {
		res := svc.Gate(runCtx(LevelEdits), fakeTool{"message"}, tools.EffectOutward, args)
		if res == nil || !res.IsError || !strings.Contains(res.ForLLM, "APPROVAL REQUIRED") {
			t.Fatalf("outward at edits must be blocked, got %+v", res)
		}
	}
	if len(st.rows) != 1 {
		t.Fatalf("the same pending call must not create duplicate requests, got %d", len(st.rows))
	}
	for _, r := range st.rows {
		if strings.Contains(r.PayloadRedacted, "sk-abcdefghijklmnopqrstuvwxyz") {
			t.Fatalf("payload must be credential-redacted: %s", r.PayloadRedacted)
		}
		if r.ExpiresAt.Before(time.Now().Add(23 * time.Hour)) {
			t.Fatal("unattended requests wait ~24h by default")
		}
	}
	// write_local passes at "edits".
	if res := svc.Gate(runCtx(LevelEdits), fakeTool{"write_file"}, tools.EffectWriteLocal, nil); res != nil {
		t.Fatal("write_local must pass at edits")
	}
}

func TestDecide_OnlyApproversAndGrantIsSingleUse(t *testing.T) {
	st := newMemStore()
	var resumed []uuid.UUID
	svc := newSvc(st, func(d *Deps) {
		d.Resume = func(_ context.Context, r *store.ApprovalRequest) error { resumed = append(resumed, r.ID); return nil }
	})
	ctx := runCtx(LevelAsk)
	args := map[string]any{"cmd": "ls"}
	svc.Gate(ctx, fakeTool{"exec"}, tools.EffectExec, args)
	var id uuid.UUID
	for k := range st.rows {
		id = k
	}

	// Forgery attempts: no identity, ordinary user, requester themselves — status must not change.
	for _, a := range []Actor{{}, {ID: "random-user"}, {ID: "requester"}} {
		if _, err := svc.Decide(ctx, id, true, a); !errors.Is(err, ErrNotApprover) {
			t.Fatalf("actor %+v: want ErrNotApprover, got %v", a, err)
		}
	}
	if st.rows[id].Status != store.ApprovalStatusPending {
		t.Fatal("a rejected decision must leave the request pending")
	}
	// Another tenant cannot decide it even as admin.
	other := store.WithTenantID(context.Background(), uuid.New())
	if _, err := svc.Decide(other, id, true, Actor{ID: "x", TenantAdmin: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant decide = %v", err)
	}

	if _, err := svc.Decide(ctx, id, true, Actor{ID: "boss"}); err != nil {
		t.Fatal(err)
	}
	if len(resumed) != 1 || resumed[0] != id {
		t.Fatalf("approved while nobody waits must trigger resume once, got %v", resumed)
	}
	// Repeating the exact call passes once; a different call or a third attempt does not.
	if res := svc.Gate(ctx, fakeTool{"exec"}, tools.EffectExec, map[string]any{"cmd": "rm -rf /"}); res == nil {
		t.Fatal("approval must not transfer to different arguments")
	}
	if res := svc.Gate(ctx, fakeTool{"exec"}, tools.EffectExec, args); res != nil {
		t.Fatalf("approved call must pass, got %+v", res)
	}
	if res := svc.Gate(ctx, fakeTool{"exec"}, tools.EffectExec, args); res == nil {
		t.Fatal("grant must be single-use")
	}
}

func TestDecide_TenantAdminAlwaysApproves(t *testing.T) {
	st := newMemStore()
	svc := newSvc(st, nil)
	ctx := runCtx(LevelAsk)
	svc.Gate(ctx, fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1})
	for id := range st.rows {
		if _, err := svc.Decide(ctx, id, false, Actor{ID: "owner", TenantAdmin: true}); err != nil {
			t.Fatal(err)
		}
		if st.rows[id].Status != store.ApprovalStatusDenied {
			t.Fatal("denied expected")
		}
	}
}

func TestGate_AttendedRunWaitsAndContinuesOnApproval(t *testing.T) {
	st := newMemStore()
	resumed := 0
	svc := newSvc(st, func(d *Deps) {
		d.Config.SyncWait = 3 * time.Second
		d.Resume = func(context.Context, *store.ApprovalRequest) error { resumed++; return nil }
	})
	ctx := store.WithTenantID(context.Background(), tenant)
	ctx = WithLevel(store.WithAgentID(tools.WithToolSessionKey(ctx, "sess-1"), agent), LevelAsk) // attended
	go func() {
		for i := 0; i < 200; i++ {
			time.Sleep(10 * time.Millisecond)
			svc.mu.Lock()
			n := len(svc.waiters)
			svc.mu.Unlock()
			if n == 0 {
				continue
			}
			st.mu.Lock()
			var id uuid.UUID
			for k := range st.rows {
				id = k
			}
			st.mu.Unlock()
			svc.Decide(ctx, id, true, Actor{ID: "boss"})
			return
		}
	}()
	if res := svc.Gate(ctx, fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1}); res != nil {
		t.Fatalf("approved while waiting: the run must continue, got %+v", res)
	}
	if resumed != 0 {
		t.Fatal("a run that was waiting must not be resumed a second time")
	}
}

func TestGate_AttendedDenied(t *testing.T) {
	st := newMemStore()
	svc := newSvc(st, func(d *Deps) { d.Config.SyncWait = 3 * time.Second })
	ctx := WithLevel(store.WithAgentID(tools.WithToolSessionKey(store.WithTenantID(context.Background(), tenant), "s"), agent), LevelAsk)
	go func() {
		for i := 0; i < 200; i++ {
			time.Sleep(10 * time.Millisecond)
			svc.mu.Lock()
			n := len(svc.waiters)
			svc.mu.Unlock()
			if n > 0 {
				st.mu.Lock()
				var id uuid.UUID
				for k := range st.rows {
					id = k
				}
				st.mu.Unlock()
				svc.Decide(ctx, id, false, Actor{ID: "boss"})
				return
			}
		}
	}()
	res := svc.Gate(ctx, fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1})
	if res == nil || !strings.Contains(res.ForLLM, "denied") {
		t.Fatalf("want denied result, got %+v", res)
	}
}

func attendedCtx(user string) context.Context {
	ctx := store.WithTenantID(context.Background(), tenant)
	ctx = store.WithUserID(ctx, user)
	return WithLevel(store.WithAgentID(tools.WithToolSessionKey(ctx, "sess-1"), agent), LevelAsk)
}

func TestGate_DecisionDuringNotifyIsNotMissed(t *testing.T) {
	st := newMemStore()
	resumed := 0
	var svc *Service
	svc = newSvc(st, func(d *Deps) {
		d.Config.SyncWait = 2 * time.Second
		d.Resume = func(context.Context, *store.ApprovalRequest) error { resumed++; return nil }
		d.Notify = func(ctx context.Context, e Event) {
			if e.Kind == "requested" { // an approver clicks the instant the request is announced
				svc.Decide(ctx, e.Request.ID, true, Actor{ID: "boss"})
			}
		}
	})
	if res := svc.Gate(attendedCtx("alice"), fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1}); res != nil {
		t.Fatalf("an approval that lands immediately must let the waiting run continue, got %+v", res)
	}
	if resumed != 0 {
		t.Fatal("a run that was waiting must not also be resumed")
	}
}

func TestGate_TwoRunsWaitingOnSameRequestAreBothReleased(t *testing.T) {
	st := newMemStore()
	svc := newSvc(st, func(d *Deps) { d.Config.SyncWait = 3 * time.Second })
	results := make(chan *tools.Result, 2)
	for range 2 {
		go func() { results <- svc.Gate(attendedCtx("alice"), fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1}) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.mu.Lock()
		n := 0
		for _, w := range svc.waiters {
			n += len(w)
		}
		svc.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var id uuid.UUID
	st.mu.Lock()
	for k := range st.rows {
		id = k
	}
	st.mu.Unlock()
	if _, err := svc.Decide(attendedCtx("x"), id, true, Actor{ID: "boss"}); err != nil {
		t.Fatal(err)
	}
	passed := 0
	for range 2 {
		if r := <-results; r == nil {
			passed++
		}
	}
	// One grant, two identical calls: exactly one proceeds, and neither hangs for the full window.
	if passed != 1 {
		t.Fatalf("single-use grant: exactly one of two identical calls passes, got %d", passed)
	}
}

func TestDecide_ApproverCannotApproveOwnRequest(t *testing.T) {
	st := newMemStore()
	svc := newSvc(st, func(d *Deps) { d.Approvers = func(context.Context, uuid.UUID) []string { return []string{"boss"} } })
	ctx := WithUnattended(attendedCtx("boss"))
	svc.Gate(ctx, fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1})
	for id := range st.rows {
		if _, err := svc.Decide(ctx, id, true, Actor{ID: "boss"}); !errors.Is(err, ErrNotApprover) {
			t.Fatalf("approver approving own request = %v, want ErrNotApprover", err)
		}
		if _, err := svc.Decide(ctx, id, true, Actor{ID: "boss", TenantAdmin: true}); err != nil {
			t.Fatalf("tenant admin may decide: %v", err)
		}
	}
}

func TestGate_MultiReplicaPollWakesWaiter(t *testing.T) {
	st := newMemStore()
	svc1 := newSvc(st, func(d *Deps) {
		d.Config.SyncWait = 2 * time.Second
		d.Config.PollInterval = 10 * time.Millisecond
	})
	svc2 := newSvc(st, func(d *Deps) {
		d.Approvers = func(context.Context, uuid.UUID) []string { return []string{"boss"} }
	})

	done := make(chan *tools.Result, 1)
	go func() {
		done <- svc1.Gate(attendedCtx("alice"), fakeTool{"message"}, tools.EffectOutward, map[string]any{"a": 1})
	}()

	var id uuid.UUID
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		for k := range st.rows {
			id = k
		}
		st.mu.Unlock()
		if id != uuid.Nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if id == uuid.Nil {
		t.Fatal("request was not created")
	}
	// Decide via svc2 (simulating another replica or CLI): svc1 must wake via DB poll.
	if _, err := svc2.Decide(attendedCtx("x"), id, true, Actor{ID: "boss"}); err != nil {
		t.Fatal(err)
	}
	if res := <-done; res != nil {
		t.Fatalf("expected Gate on replica 1 to proceed after replica 2 decided, got %+v", res)
	}
}
