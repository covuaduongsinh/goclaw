package methods

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/gateway"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

type memoryUndoer interface {
	Undo(ctx context.Context, agentID, revID uuid.UUID, requester string, admin bool) (*store.MemoryRevision, error)
}

// MemoryRevisionsMethods handles memory.revisions.list and memory.revisions.undo.
type MemoryRevisionsMethods struct {
	revisions store.MemoryRevisionStore
	undo      memoryUndoer
}

func NewMemoryRevisionsMethods(revs store.MemoryRevisionStore, undo memoryUndoer) *MemoryRevisionsMethods {
	return &MemoryRevisionsMethods{revisions: revs, undo: undo}
}

func (m *MemoryRevisionsMethods) Register(router *gateway.MethodRouter) {
	router.Register(protocol.MethodMemoryRevisionsList, m.handleList)
	router.Register(protocol.MethodMemoryRevisionsUndo, m.handleUndo)
}

func isAdminClient(c *gateway.Client) bool {
	return permissions.HasMinRole(c.Role(), permissions.RoleAdmin)
}

func (m *MemoryRevisionsMethods) handleList(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	var p struct {
		AgentID string `json:"agentId"`
		Path    string `json:"path"`
		UserID  string `json:"userId"`
		Before  string `json:"before"`
		Limit   int    `json:"limit"`
	}
	if req.Params != nil {
		_ = json.Unmarshal(req.Params, &p)
	}
	locale := store.LocaleFromContext(ctx)
	aid, err := uuid.Parse(p.AgentID)
	if err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidID, "agent")))
		return
	}
	f := store.MemoryRevisionFilter{AgentID: aid, Path: p.Path, Limit: p.Limit}
	if t, err := time.Parse(time.RFC3339Nano, p.Before); err == nil {
		f.Before = t
	}
	switch {
	case !isAdminClient(client):
		f.OnlyUser, f.UserID = true, client.UserID()
	case p.UserID != "":
		f.OnlyUser, f.UserID = true, p.UserID
	}
	revs, err := m.revisions.List(ctx, f)
	if err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
		return
	}
	if revs == nil {
		revs = []store.MemoryRevision{}
	}
	client.SendResponse(protocol.NewOKResponse(req.ID, map[string]any{"revisions": revs}))
}

func (m *MemoryRevisionsMethods) handleUndo(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	var p struct {
		AgentID    string `json:"agentId"`
		RevisionID string `json:"revisionId"`
	}
	if req.Params != nil {
		_ = json.Unmarshal(req.Params, &p)
	}
	locale := store.LocaleFromContext(ctx)
	aid, err1 := uuid.Parse(p.AgentID)
	rid, err2 := uuid.Parse(p.RevisionID)
	if err1 != nil || err2 != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidID, "revision")))
		return
	}
	rev, err := m.undo.Undo(ctx, aid, rid, client.UserID(), isAdminClient(client))
	switch {
	case errors.Is(err, memoryguard.ErrRevisionNotFound):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrNotFound, i18n.T(locale, i18n.MsgMemoryRevisionNotFound)))
	case errors.Is(err, memoryguard.ErrRevisionForbidden):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrUnauthorized, i18n.T(locale, i18n.MsgMemoryRevisionForbidden)))
	case errors.Is(err, memoryguard.ErrRevisionNoop):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionNoop)))
	case errors.Is(err, memoryguard.ErrRevisionConflict):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionConflict)))
	case errors.Is(err, memoryguard.ErrRevisionNotUndoable):
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionNotUndoable)))
	case err != nil:
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
	default:
		client.SendResponse(protocol.NewOKResponse(req.ID, map[string]any{"status": "ok", "path": rev.Path, "userId": rev.UserID}))
	}
}
