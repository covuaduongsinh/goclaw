package methods

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/approval"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/gateway"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// ToolApprovalMethods handles tool.approval.list / approve / deny (persistent approvals).
// A decision is accepted only from this authenticated WebSocket client; the service checks that
// the client is a tenant admin or one of the agent's approvers.
type ToolApprovalMethods struct {
	svc      *approval.Service
	eventBus bus.EventPublisher
}

func NewToolApprovalMethods(svc *approval.Service, eventBus bus.EventPublisher) *ToolApprovalMethods {
	return &ToolApprovalMethods{svc: svc, eventBus: eventBus}
}

func (m *ToolApprovalMethods) Register(router *gateway.MethodRouter) {
	router.Register(protocol.MethodToolApprovalList, m.handleList)
	router.Register(protocol.MethodToolApprovalApprove, func(ctx context.Context, c *gateway.Client, r *protocol.RequestFrame) {
		m.decide(ctx, c, r, true)
	})
	router.Register(protocol.MethodToolApprovalDeny, func(ctx context.Context, c *gateway.Client, r *protocol.RequestFrame) {
		m.decide(ctx, c, r, false)
	})
}

// actorOf builds the deciding identity. Agent-approver matching needs a server-verified user ID: an
// ID the client merely claimed at connect time must not let it act as a named approver. Tenant
// admins are authorized by role, so they get a labelled (unverified) ID for the audit trail.
func actorOf(c *gateway.Client) approval.Actor {
	admin := isAdminClient(c)
	id := ""
	switch {
	case c.UserIDVerified():
		id = c.UserID()
	case admin:
		id = "unverified:" + c.UserID()
	}
	return approval.Actor{ID: id, TenantAdmin: admin}
}

func (m *ToolApprovalMethods) handleList(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	var p struct {
		Status  string `json:"status"`
		AgentID string `json:"agentId"`
		Limit   int    `json:"limit"`
	}
	if req.Params != nil {
		_ = json.Unmarshal(req.Params, &p)
	}
	f := store.ApprovalFilter{Status: p.Status, Limit: p.Limit}
	if id, err := uuid.Parse(p.AgentID); err == nil {
		f.AgentID = id
	}
	rows, err := m.svc.ListFor(ctx, actorOf(client), f)
	if err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
		return
	}
	if rows == nil {
		rows = []store.ApprovalRequest{}
	}
	client.SendResponse(protocol.NewOKResponse(req.ID, map[string]any{"requests": rows}))
}

func (m *ToolApprovalMethods) decide(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame, approve bool) {
	locale := store.LocaleFromContext(ctx)
	var p struct {
		ID string `json:"id"`
	}
	if req.Params != nil {
		_ = json.Unmarshal(req.Params, &p)
	}
	id, err := uuid.Parse(p.ID)
	if err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidID, "id")))
		return
	}
	r, err := m.svc.Decide(ctx, id, approve, actorOf(client))
	switch {
	case errors.Is(err, approval.ErrNotFound):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrNotFound, i18n.T(locale, i18n.MsgApprovalNotFound)))
		return
	case errors.Is(err, approval.ErrNotApprover):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrUnauthorized, i18n.T(locale, i18n.MsgApprovalNotApprover)))
		return
	case errors.Is(err, store.ErrApprovalNotPending):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgApprovalNotPending)))
		return
	case err != nil:
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
		return
	}
	client.SendResponse(protocol.NewOKResponse(req.ID, map[string]any{"request": r}))
	action := "tool.approval.denied"
	if approve {
		action = "tool.approval.approved"
	}
	emitAudit(m.eventBus, client, action, "tool_approval", p.ID)
}
