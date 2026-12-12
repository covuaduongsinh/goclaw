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
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/providerresolve"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/roomrouter"
	"github.com/nextlevelbuilder/goclaw/internal/scheduler"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// approvalWiring owns the late-bound scheduler the approval service resumes runs on (the
// scheduler is created after the tool registry that needs the gate).
type approvalWiring struct {
	svc     *approval.Service
	stores  *store.Stores
	bus     *bus.MessageBus
	sched   atomic.Pointer[scheduler.Scheduler]
	chanMgr atomic.Pointer[channels.Manager]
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
		Notify:    func(ctx context.Context, e approval.Event) { notifyApproval(ctx, msgBus, w.chanMgr.Load(), stores, e) },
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

// start binds the scheduler and channel manager, and starts the expiry sweep.
func (w *approvalWiring) start(ctx context.Context, sched *scheduler.Scheduler, chanMgr *channels.Manager) {
	if w == nil {
		return
	}
	w.sched.Store(sched)
	if chanMgr != nil {
		w.chanMgr.Store(chanMgr)
		chanMgr.SetApprovalDecider(w.decideFromChannel)
	}
	go w.svc.RunExpiry(ctx, time.Minute)
	go retentionSweep(ctx, w.stores)
}

func (w *approvalWiring) decideFromChannel(ctx context.Context, channelType, senderID, reqIDStr string, approve bool) (string, error) {
	reqID, err := uuid.Parse(reqIDStr)
	if err != nil {
		return "", fmt.Errorf("invalid approval request ID")
	}
	actorID := senderID
	linked := false
	if w.stores != nil && w.stores.Contacts != nil {
		if resolved, err := w.stores.Contacts.ResolveTenantUserID(ctx, channelType, senderID); err == nil && resolved != "" {
			actorID = resolved
			linked = true
		}
	}
	var isAdmin bool
	if linked && w.stores != nil && w.stores.Tenants != nil {
		tenantID := store.TenantIDFromContext(ctx)
		if tenantID == uuid.Nil {
			tenantID = store.MasterTenantID
		}
		if role, err := w.stores.Tenants.GetUserRole(ctx, tenantID, actorID); err == nil {
			isAdmin = role == store.TenantRoleAdmin || role == store.TenantRoleOwner
		}
	}
	if _, err := w.svc.Decide(ctx, reqID, approve, approval.Actor{ID: actorID, TenantAdmin: isAdmin}); err != nil {
		return "", err
	}
	if approve {
		return "✅ Approved", nil
	}
	return "⛔ Denied", nil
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
	if r.PayloadRedacted != "" && r.PayloadRedacted != "{}" {
		prompt += fmt.Sprintf("\nApproved arguments (credentials redacted): %s", r.PayloadRedacted)
	}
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
		if o.Result != nil && r.Channel != "" && !channels.IsInternalChannel(r.Channel) && r.ChatID != "" && o.Result.Content != "" {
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

// notifyApproval broadcasts the WS event for the web UI, sends interactive approval cards
// (or Web UI links on unsupported channels) to the origin chat and approver DMs, and reports
// decisions/expirations back to the requester's chat.
func notifyApproval(ctx context.Context, msgBus *bus.MessageBus, chanMgr *channels.Manager, stores *store.Stores, e approval.Event) {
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
	locale := store.LocaleFromContext(ctx)

	if e.Kind == "requested" {
		card := channels.ApprovalCard{
			RequestID:       r.ID.String(),
			AgentID:         r.AgentID.String(),
			ToolName:        r.ToolName,
			EffectClass:     r.EffectClass,
			PayloadRedacted: r.PayloadRedacted,
			RequestedBy:     r.RequestedBy,
			ExpiresAt:       r.ExpiresAt,
		}
		sent := map[string]bool{}
		sendPrompt := func(chName, chatID string) {
			if chName == "" || channels.IsInternalChannel(chName) || chatID == "" {
				return
			}
			key := chName + "|" + chatID
			if sent[key] {
				return
			}
			sent[key] = true
			if chanMgr != nil && chanMgr.SendApprovalCard(ctx, chName, chatID, card) {
				return
			}
			text := i18n.T(locale, i18n.MsgApprovalLinkChat, r.ToolName, r.ID.String(), "/approvals")
			msgBus.PublishOutbound(bus.OutboundMessage{Channel: chName, ChatID: chatID, Content: text, TenantID: r.TenantID})
		}
		sendPrompt(r.Channel, r.ChatID)
		notifyApproverDMs(ctx, stores, r, sendPrompt)
		return
	}

	if r.Channel == "" || channels.IsInternalChannel(r.Channel) || r.ChatID == "" {
		return
	}
	var text string
	switch {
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

func notifyApproverDMs(ctx context.Context, stores *store.Stores, r store.ApprovalRequest, send func(chName, chatID string)) {
	if stores == nil || stores.Contacts == nil {
		return
	}
	tenantCtx := store.WithTenantID(ctx, r.TenantID)
	seenUsers := map[string]bool{}
	var userIDs []string
	addUser := func(uid string) {
		if uid != "" && !seenUsers[uid] {
			seenUsers[uid] = true
			userIDs = append(userIDs, uid)
		}
	}
	for _, uid := range agentApprovers(stores.Agents)(tenantCtx, r.AgentID) {
		addUser(uid)
	}
	var mergedIDs []uuid.UUID
	if stores.Tenants != nil {
		if users, err := stores.Tenants.ListUsers(tenantCtx, r.TenantID); err == nil {
			for _, u := range users {
				if u.Role == store.TenantRoleAdmin || u.Role == store.TenantRoleOwner {
					addUser(u.UserID)
				}
				if seenUsers[u.UserID] && u.ID != uuid.Nil {
					mergedIDs = append(mergedIDs, u.ID)
				}
			}
		}
	}
	for _, mid := range mergedIDs {
		contacts, err := stores.Contacts.GetContactsByMergedID(tenantCtx, mid)
		if err != nil {
			continue
		}
		for _, c := range contacts {
			chName := c.ChannelType
			if c.ChannelInstance != nil && *c.ChannelInstance != "" {
				chName = *c.ChannelInstance
			}
			send(chName, c.SenderID)
		}
	}
	for _, uid := range userIDs {
		contacts, err := stores.Contacts.ListContacts(tenantCtx, store.ContactListOpts{
			PeerKind: "direct",
			Search:   uid,
			Limit:    10,
		})
		if err != nil {
			continue
		}
		for _, c := range contacts {
			if c.UserID != nil && *c.UserID == uid {
				chName := c.ChannelType
				if c.ChannelInstance != nil && *c.ChannelInstance != "" {
					chName = *c.ChannelInstance
				}
				send(chName, c.SenderID)
			}
		}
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
			if stores.Rooms != nil {
				if n, err := stores.Rooms.PurgeDecisionsOlderThan(ctx, cutoff); err != nil {
					slog.Warn("room_decisions.retention_failed", "error", err)
				} else if n > 0 {
					slog.Info("room_decisions.retention", "deleted", n)
				}
			}
		}
	}
}

func setupRoomRouter(stores *store.Stores, registry *providers.Registry, channelMgr *channels.Manager) {
	if stores == nil || stores.Rooms == nil || channelMgr == nil {
		return
	}
	channelMgr.SetRoomRouter(func(ctx context.Context, in channels.RoomRouteInput) (bool, bool) {
		room, err := stores.Rooms.GetRoomByTarget(ctx, in.Platform, in.ChatID, in.TopicID)
		if err != nil {
			slog.Warn("roomrouter.lookup_failed", "platform", in.Platform, "chat_id", in.ChatID, "error", err)
			return false, false
		}
		if room == nil || room.Mode != store.RoomModeAuto {
			return false, false
		}
		prov, model := providerresolve.ResolveBackgroundProvider(ctx, room.TenantID, registry, stores.SystemConfigs)
		router := roomrouter.New(stores.Rooms, &roomrouter.ProviderScorer{Provider: prov, Model: model})
		res := router.ShouldRespond(ctx, room, roomrouter.IncomingMessage{
			Platform:       in.Platform,
			ChatID:         in.ChatID,
			TopicID:        in.TopicID,
			MessageKey:     in.MessageKey,
			SenderID:       in.SenderID,
			SenderUsername: in.SenderUsername,
			SenderIsBot:    in.SenderIsBot,
			Text:           in.Text,
		})
		if res.PeerBotLoop {
			return true, false
		}
		if res.FallbackFixed {
			return false, false
		}
		for _, ag := range res.DecidedAgents {
			if ag == in.MyAgentID {
				return true, true
			}
		}
		return true, false
	})
}
