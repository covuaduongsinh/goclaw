package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/agent"
	"github.com/nextlevelbuilder/goclaw/internal/approval"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/scheduler"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// approvalWiring owns the late-bound scheduler the approval service resumes runs on (the
// scheduler is created after the tool registry that needs the gate).
type approvalWiring struct {
	svc    *approval.Service
	stores *store.Stores
	bus    *bus.MessageBus
	sched  atomic.Pointer[scheduler.Scheduler]
}

// setupApprovals builds the persistent approval service and installs it as the tool registry's
// gate. Agents default to approval level "full", so nothing changes until an agent opts in.
func setupApprovals(stores *store.Stores, toolsReg *tools.Registry, msgBus *bus.MessageBus) *approvalWiring {
	if stores == nil || stores.Approvals == nil {
		return nil
	}
	w := &approvalWiring{bus: msgBus, stores: stores}
	w.svc = approval.NewService(approval.Deps{
		Store:     stores.Approvals,
		Approvers: agentApprovers(stores.Agents),
		Notify:    func(ctx context.Context, e approval.Event) { notifyApproval(ctx, msgBus, e) },
		Resume:    w.resume,
	})
	toolsReg.SetApprovalGate(w.svc)
	return w
}

// agentApprovers resolves an agent's configured approver user IDs (other_config.approval).
func agentApprovers(agents store.AgentStore) func(context.Context, uuid.UUID) []string {
	return func(ctx context.Context, id uuid.UUID) []string {
		if agents == nil {
			return nil
		}
		ag, err := agents.GetByID(ctx, id)
		if err != nil || ag == nil {
			return nil
		}
		return approval.PolicyFromOtherConfig(ag.OtherConfig).Approvers
	}
}

// start binds the scheduler and starts the expiry sweep.
func (w *approvalWiring) start(ctx context.Context, sched *scheduler.Scheduler) {
	if w == nil {
		return
	}
	w.sched.Store(sched)
	go w.svc.RunExpiry(ctx, time.Minute)
	go retentionSweep(ctx, w.stores)
}

// resume continues a run whose request was approved while nobody was waiting synchronously: it
// asks the agent, in the same session, to repeat the approved call. The gate lets exactly that call
// through (single-use grant bound to the argument hash); anything else is blocked again.
func (w *approvalWiring) resume(ctx context.Context, r *store.ApprovalRequest) error {
	sched := w.sched.Load()
	if sched == nil {
		return fmt.Errorf("scheduler not ready")
	}
	prompt := fmt.Sprintf("[Approval granted] Request %s for tool %q was approved by an authorized approver. "+
		"Repeat that exact tool call now with the same arguments, then continue the original task.", r.ID, r.ToolName)
	// Fresh context: never inherit the approver's role/tenant slug from the deciding request (it
	// would run the requester's turn with the approver's privileges). Level and unattended are
	// restored from the request so the resumed run is exactly as strict as the original.
	runCtx := store.WithTenantID(context.Background(), r.TenantID)
	runCtx = approval.WithResumeAgent(runCtx, r.AgentID.String())
	runCtx = approval.WithLevel(runCtx, approval.Level(r.Level))
	if r.Unattended {
		runCtx = approval.WithUnattended(runCtx)
	}
	go func() {
		out := sched.Schedule(runCtx, scheduler.LaneMain, agent.RunRequest{
			SessionKey: r.SessionKey, Message: prompt, Channel: r.Channel, ChatID: r.ChatID,
			PeerKind: r.PeerKind, UserID: r.RequestedBy, RunID: "approval:" + r.ID.String(),
			TraceName: "Approval resume", TraceTags: []string{"approval"},
		})
		o := <-out
		if err := o.Failure(); err != nil {
			slog.Warn("approval.resume_run_failed", "request", r.ID, "error", err)
			return
		}
		if o.Result != nil && r.Channel != "" && r.ChatID != "" && o.Result.Content != "" {
			w.publishChat(r, o.Result.Content)
		}
	}()
	return nil
}

func (w *approvalWiring) publishChat(r *store.ApprovalRequest, text string) {
	// Delivery goes through the shared outbound bus, like cron results.
	if w.bus != nil {
		w.bus.PublishOutbound(bus.OutboundMessage{Channel: r.Channel, ChatID: r.ChatID, Content: text, TenantID: r.TenantID})
	}
}

// notifyApproval broadcasts the WS event for the web UI and tells the requester's chat about the
// outcome of requests that were decided or expired while the run was not waiting.
func notifyApproval(ctx context.Context, msgBus *bus.MessageBus, e approval.Event) {
	if msgBus == nil {
		return
	}
	name := protocol.EventToolApprovalRes
	if e.Kind == "requested" {
		name = protocol.EventToolApprovalReq
	}
	msgBus.Broadcast(bus.Event{Name: name, TenantID: e.Request.TenantID, Payload: map[string]any{
		"id": e.Request.ID, "kind": e.Kind, "status": e.Request.Status, "agentId": e.Request.AgentID,
		"toolName": e.Request.ToolName, "effectClass": e.Request.EffectClass, "sessionKey": e.Request.SessionKey,
		"expiresAt": e.Request.ExpiresAt,
	}})
	r := e.Request
	if r.Channel == "" || r.ChatID == "" {
		return
	}
	locale := store.LocaleFromContext(ctx)
	var text string
	switch {
	case e.Kind == "requested":
		text = i18n.T(locale, i18n.MsgApprovalWaitingChat, r.ToolName)
	case e.Kind == "expired":
		text = i18n.T(locale, i18n.MsgApprovalExpiredChat, r.ToolName)
	case r.Status == store.ApprovalStatusDenied:
		text = i18n.T(locale, i18n.MsgApprovalDeniedChat, r.ToolName)
	case r.Status == store.ApprovalStatusApproved:
		text = i18n.T(locale, i18n.MsgApprovalGrantedChat, r.ToolName)
	}
	if text != "" {
		msgBus.PublishOutbound(bus.OutboundMessage{Channel: r.Channel, ChatID: r.ChatID, Content: text, TenantID: r.TenantID})
	}
}

// retentionSweep deletes decided approval requests and replay-ledger rows older than 30 days
// (a replay guard only matters for retries/reclaims, which happen within hours).
func retentionSweep(ctx context.Context, stores *store.Stores) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().Add(-30 * 24 * time.Hour)
			if stores.Approvals != nil {
				if n, err := stores.Approvals.PurgeAllOlderThan(ctx, cutoff); err != nil {
					slog.Warn("approval.retention_failed", "error", err)
				} else if n > 0 {
					slog.Info("approval.retention", "deleted", n)
				}
			}
			if stores.RunEffects != nil {
				if n, err := stores.RunEffects.PurgeAllOlderThan(ctx, cutoff); err != nil {
					slog.Warn("run_effects.retention_failed", "error", err)
				} else if n > 0 {
					slog.Info("run_effects.retention", "deleted", n)
				}
			}
		}
	}
}
