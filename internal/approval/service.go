package approval

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Config tunes the service. Zero values take the defaults.
type Config struct {
	ExpireAfter  time.Duration // how long an unattended request waits for a decision (default 24h)
	SyncWait     time.Duration // how long an attended run blocks for a decision (default 2m)
	GrantTTL     time.Duration // how long an approval stays usable to repeat the call (default 1h)
	PollInterval time.Duration // DB poll interval in waitOn for multi-replica / CLI decisions (default 1s)
}

func (c Config) withDefaults() Config {
	if c.ExpireAfter <= 0 {
		c.ExpireAfter = 24 * time.Hour
	}
	if c.SyncWait <= 0 {
		c.SyncWait = 2 * time.Minute
	}
	if c.GrantTTL <= 0 {
		c.GrantTTL = time.Hour
	}
	if c.PollInterval <= 0 {
		c.PollInterval = time.Second
	}
	return c
}

// Event is published when a request is created or leaves the pending state.
type Event struct {
	Kind    string // "requested" | "resolved" | "expired"
	Request store.ApprovalRequest
}

// Deps are the service's collaborators. Notify and Resume may be nil.
type Deps struct {
	Store store.ApprovalStore
	// Approvers lists the agent's configured approver user IDs (tenant admins are implicit).
	Approvers func(ctx context.Context, agentID uuid.UUID) []string
	Notify    func(ctx context.Context, e Event)
	// Resume continues a run whose request was approved while nobody was waiting synchronously.
	Resume func(ctx context.Context, r *store.ApprovalRequest) error
	Config Config
	Now    func() time.Time
}

// Actor is the authenticated identity attempting a decision. It must come from an authenticated
// WS/HTTP session or a channel button callback — never from message text.
type Actor struct {
	ID          string
	TenantAdmin bool
}

// Errors returned by Decide.
var (
	ErrNotApprover = errors.New("actor is not an approver for this request")
	ErrNotFound    = errors.New("approval request not found")
)

// Service persists approval requests and decides them.
type Service struct {
	d       Deps
	cfg     Config
	mu      sync.Mutex
	waiters map[uuid.UUID][]chan string
}

// NewService builds a service. d.Store is required.
func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Service{d: d, cfg: d.Config.withDefaults(), waiters: map[uuid.UUID][]chan string{}}
}

// ArgsHash binds an approval to one exact call.
func ArgsHash(toolName string, args map[string]any) string {
	b, _ := json.Marshal(args) // map keys are sorted: canonical
	h := sha256.Sum256(append([]byte(toolName+"\x00"), b...))
	return fmt.Sprintf("%x", h[:])
}

// Gate implements tools.ApprovalGate. It returns nil to let the call proceed, or a result that
// replaces the call (denied / waiting for approval).
func (s *Service) Gate(ctx context.Context, tool tools.Tool, class tools.EffectClass, args map[string]any) *tools.Result {
	if !Needs(LevelFromContext(ctx), class) {
		return nil
	}
	agentID := store.AgentIDFromContext(ctx)
	sessionKey := tools.ToolSessionKeyFromCtx(ctx)
	hash := ArgsHash(tool.Name(), args)
	now := s.d.Now()

	// An approved request for this exact call is single-use: the run repeats the call and passes.
	if ok, err := s.d.Store.ConsumeGrant(ctx, agentID, sessionKey, tool.Name(), hash, now); err != nil {
		slog.Warn("approval.consume_failed", "tool", tool.Name(), "error", err)
		return tools.ErrorResult("approval check failed; the operation was not performed")
	} else if ok {
		return nil
	}

	req, err := s.d.Store.FindPending(ctx, agentID, sessionKey, tool.Name(), hash, now)
	if err != nil {
		slog.Warn("approval.find_failed", "tool", tool.Name(), "error", err)
		return tools.ErrorResult("approval check failed; the operation was not performed")
	}
	attended := !Unattended(ctx) && s.cfg.SyncWait > 0
	created := false
	if req == nil {
		req = &store.ApprovalRequest{
			ID: uuid.Must(uuid.NewV7()), AgentID: agentID, SessionKey: sessionKey,
			Channel: tools.ToolChannelFromCtx(ctx), ChatID: tools.ToolChatIDFromCtx(ctx),
			PeerKind: tools.ToolPeerKindFromCtx(ctx), ToolName: tool.Name(), EffectClass: string(class),
			ArgsHash: hash, PayloadRedacted: redactedPayload(ctx, args), RequestedBy: store.UserIDFromContext(ctx),
			Level: string(LevelFromContext(ctx)), Unattended: Unattended(ctx),
			ExpiresAt: now.Add(s.cfg.ExpireAfter),
		}
		if rc := store.RunContextFromCtx(ctx); rc != nil {
			req.RunID = rc.RunID
		}
		created = true
	}
	// Register as a waiter BEFORE the request becomes visible/notified, so a decision that arrives
	// immediately cannot be missed (it would otherwise be treated as "nobody waiting" and resumed
	// while this run still sleeps).
	var ch chan string
	if attended {
		ch = s.register(req.ID)
		defer s.unregister(req.ID, ch)
	}
	if created {
		if err := s.d.Store.Create(ctx, req); err != nil {
			slog.Warn("approval.create_failed", "tool", tool.Name(), "error", err)
			return tools.ErrorResult("could not record the approval request; the operation was not performed")
		}
		s.notify(ctx, Event{Kind: "requested", Request: *req})
	}

	if attended {
		status := s.waitOn(ctx, req.ID, ch)
		if status == "" { // timeout/cancel: a decision may still have landed in the gap
			if cur, err := s.d.Store.Get(ctx, req.ID); err == nil {
				status = cur.Status
			}
		}
		switch status {
		case store.ApprovalStatusApproved:
			if ok, _ := s.d.Store.ConsumeGrant(ctx, agentID, sessionKey, tool.Name(), hash, s.d.Now()); ok {
				return nil
			}
			// Approved but this run could not use the grant (cancelled, DB error, a sibling call took
			// it): hand it to the resume path so the approval is not lost.
			if s.d.Resume != nil {
				if cur, err := s.d.Store.Get(ctx, req.ID); err == nil {
					go func() { _ = s.d.Resume(context.WithoutCancel(ctx), cur) }()
				}
			}
		case store.ApprovalStatusDenied:
			return tools.ErrorResult(fmt.Sprintf("approval %s was denied by an approver; the operation was not performed", req.ID))
		}
	}
	return tools.ErrorResult(fmt.Sprintf(
		"APPROVAL REQUIRED: %q needs a human decision (request %s). It was NOT performed. "+
			"Tell the user it is waiting for approval; do not retry now. If it is approved you will be asked to repeat the exact same call.",
		tool.Name(), req.ID))
}

func (s *Service) register(id uuid.UUID) chan string {
	ch := make(chan string, 1)
	s.mu.Lock()
	s.waiters[id] = append(s.waiters[id], ch)
	s.mu.Unlock()
	return ch
}

func (s *Service) unregister(id uuid.UUID, ch chan string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.waiters[id]
	for i, c := range cur {
		if c == ch {
			cur = append(cur[:i:i], cur[i+1:]...)
			break
		}
	}
	if len(cur) == 0 {
		delete(s.waiters, id)
	} else {
		s.waiters[id] = cur
	}
}

// waitOn blocks until the request is decided (in-process or via DB poll from another replica/CLI),
// the sync window ends, or ctx is cancelled. It returns the decided status, or "" on timeout/cancel.
func (s *Service) waitOn(ctx context.Context, id uuid.UUID, ch chan string) string {
	t := time.NewTimer(s.cfg.SyncWait)
	defer t.Stop()
	poll := time.NewTicker(s.cfg.PollInterval)
	defer poll.Stop()
	for {
		select {
		case st := <-ch:
			return st
		case <-poll.C:
			if cur, err := s.d.Store.Get(ctx, id); err == nil && cur != nil && cur.Status != store.ApprovalStatusPending {
				return cur.Status
			}
		case <-t.C:
			return ""
		case <-ctx.Done():
			return ""
		}
	}
}

// Decide records an approver's decision. approve=false denies.
func (s *Service) Decide(ctx context.Context, id uuid.UUID, approve bool, actor Actor) (*store.ApprovalRequest, error) {
	req, err := s.d.Store.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if !s.canDecide(ctx, req, actor) {
		slog.Warn("security.approval_decide_rejected", "request", id, "actor", actor.ID)
		return nil, ErrNotApprover
	}
	status := store.ApprovalStatusDenied
	if approve {
		status = store.ApprovalStatusApproved
	}
	now := s.d.Now()
	decided, err := s.d.Store.Decide(ctx, id, status, actor.ID, now, now.Add(s.cfg.GrantTTL))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	chs := append([]chan string(nil), s.waiters[id]...)
	s.mu.Unlock()
	attended := len(chs) > 0
	for _, ch := range chs {
		ch <- status // buffered (cap 1, one send each); the waiting run continues by itself
	}
	s.notify(ctx, Event{Kind: "resolved", Request: *decided})
	if approve && !attended && s.d.Resume != nil {
		if err := s.d.Resume(ctx, decided); err != nil {
			slog.Warn("approval.resume_failed", "request", id, "error", err)
		}
	}
	return decided, nil
}

func (s *Service) canDecide(ctx context.Context, req *store.ApprovalRequest, a Actor) bool {
	if a.ID == "" {
		return false
	}
	if a.TenantAdmin {
		return true
	}
	if a.ID == req.RequestedBy {
		return false // an approver never approves their own request (admins may)
	}
	if s.d.Approvers == nil {
		return false
	}
	return slices.Contains(s.d.Approvers(ctx, req.AgentID), a.ID)
}

// List returns the tenant's requests (newest first).
func (s *Service) List(ctx context.Context, f store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	return s.d.Store.List(ctx, f)
}

// Get returns one request of the tenant in ctx.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*store.ApprovalRequest, error) {
	return s.d.Store.Get(ctx, id)
}

// ExpireOnce marks overdue pending requests expired (all tenants) and notifies.
func (s *Service) ExpireOnce(ctx context.Context) {
	expired, err := s.d.Store.ExpireDue(ctx, s.d.Now())
	if err != nil {
		slog.Warn("approval.expire_failed", "error", err)
		return
	}
	for _, r := range expired {
		s.notify(store.WithTenantID(ctx, r.TenantID), Event{Kind: "expired", Request: r})
	}
}

// RunExpiry calls ExpireOnce every interval until ctx ends.
func (s *Service) RunExpiry(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.ExpireOnce(ctx)
		}
	}
}

func (s *Service) notify(ctx context.Context, e Event) {
	if s.d.Notify != nil {
		s.d.Notify(ctx, e)
	}
}

// redactedPayload renders the tool arguments for display with credentials scrubbed from every
// string leaf; oversized payloads are replaced by a truncated preview.
func redactedPayload(ctx context.Context, args map[string]any) string {
	b, err := json.Marshal(redactValue(ctx, args))
	if err != nil {
		return "{}"
	}
	if len(b) > 8192 {
		p, _ := json.Marshal(map[string]any{"truncated": true, "preview": string(b[:2000])})
		return string(p)
	}
	return string(b)
}

func redactValue(ctx context.Context, v any) any {
	switch x := v.(type) {
	case string:
		return tools.ScrubCredentialsCtx(ctx, x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = redactValue(ctx, e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = redactValue(ctx, e)
		}
		return out
	default:
		return v
	}
}

// ListFor returns the requests the actor may see: tenant admins see all, other users only those of
// agents they are an approver for.
func (s *Service) ListFor(ctx context.Context, actor Actor, f store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	all, err := s.d.Store.List(ctx, f)
	if err != nil || actor.TenantAdmin {
		return all, err
	}
	allowed := map[uuid.UUID]bool{}
	out := all[:0]
	for _, r := range all {
		ok, seen := allowed[r.AgentID]
		if !seen {
			ok = s.canDecide(ctx, &r, actor)
			allowed[r.AgentID] = ok
		}
		if ok {
			out = append(out, r)
		}
	}
	return out, nil
}
