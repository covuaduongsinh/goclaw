package http

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// memoryUndoer restores a memory document to its state before a journal revision.
type memoryUndoer interface {
	Undo(ctx context.Context, agentID, revID uuid.UUID, requester string, admin bool) (*store.MemoryRevision, error)
}

// SetRevisions enables the memory history endpoints. Without it they answer 501.
func (h *MemoryHandler) SetRevisions(revs store.MemoryRevisionStore, undo memoryUndoer, tenants store.TenantStore) {
	h.revisions, h.undo, h.tenants = revs, undo, tenants
}

func (h *MemoryHandler) registerRevisionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/agents/{agentID}/memory/revisions", h.auth(h.handleListRevisions))
	mux.HandleFunc("GET /v1/agents/{agentID}/memory/revisions/{rid}", h.auth(h.handleGetRevision))
	mux.HandleFunc("POST /v1/agents/{agentID}/memory/revisions/{rid}/undo", h.auth(h.handleUndoRevision))
}

// isTenantAdmin is the non-writing counterpart of requireTenantAdmin.
func isTenantAdmin(ctx context.Context, ts store.TenantStore) bool {
	if store.IsOwnerRole(ctx) || store.RoleFromContext(ctx) == string(permissions.RoleAdmin) {
		return true
	}
	tid := store.TenantIDFromContext(ctx)
	if ts == nil || tid == uuid.Nil {
		return false
	}
	role, err := ts.GetUserRole(ctx, tid, store.UserIDFromContext(ctx))
	return err == nil && (role == store.TenantRoleOwner || role == store.TenantRoleAdmin)
}

func (h *MemoryHandler) revisionCtx(w http.ResponseWriter, r *http.Request) (agent uuid.UUID, admin, ok bool) {
	if h.revisions == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "memory history not available"})
		return uuid.Nil, false, false
	}
	raw, rok := h.resolveAgentID(w, r)
	if !rok {
		return uuid.Nil, false, false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, false, false
	}
	return id, isTenantAdmin(r.Context(), h.tenants), true
}

func (h *MemoryHandler) handleListRevisions(w http.ResponseWriter, r *http.Request) {
	agent, admin, ok := h.revisionCtx(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := store.MemoryRevisionFilter{AgentID: agent, Path: q.Get("path")}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil {
		f.Limit = n
	}
	if b := q.Get("before"); b != "" {
		if t, err := time.Parse(time.RFC3339Nano, b); err == nil {
			f.Before = t
		}
	}
	switch {
	case !admin:
		f.OnlyUser, f.UserID = true, store.UserIDFromContext(r.Context())
	case q.Has("user_id"):
		f.OnlyUser, f.UserID = true, q.Get("user_id")
	}
	revs, err := h.revisions.List(r.Context(), f)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if revs == nil {
		revs = []store.MemoryRevision{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revs})
}

func (h *MemoryHandler) handleGetRevision(w http.ResponseWriter, r *http.Request) {
	agent, admin, ok := h.revisionCtx(w, r)
	if !ok {
		return
	}
	locale := store.LocaleFromContext(r.Context())
	rid, err := uuid.Parse(r.PathValue("rid"))
	if err != nil {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidID, "revision"))
		return
	}
	rev, err := h.revisions.Get(r.Context(), rid)
	if err != nil || rev == nil || rev.AgentID != agent {
		writeError(w, http.StatusNotFound, protocol.ErrNotFound, i18n.T(locale, i18n.MsgMemoryRevisionNotFound))
		return
	}
	if !admin && rev.UserID != store.UserIDFromContext(r.Context()) {
		writeError(w, http.StatusForbidden, protocol.ErrUnauthorized, i18n.T(locale, i18n.MsgMemoryRevisionForbidden))
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

func (h *MemoryHandler) handleUndoRevision(w http.ResponseWriter, r *http.Request) {
	agent, admin, ok := h.revisionCtx(w, r)
	if !ok {
		return
	}
	locale := store.LocaleFromContext(r.Context())
	rid, err := uuid.Parse(r.PathValue("rid"))
	if err != nil {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidID, "revision"))
		return
	}
	if h.undo == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "memory undo not available"})
		return
	}
	rev, err := h.undo.Undo(r.Context(), agent, rid, store.UserIDFromContext(r.Context()), admin)
	switch {
	case errors.Is(err, memoryguard.ErrRevisionNotFound):
		writeError(w, http.StatusNotFound, protocol.ErrNotFound, i18n.T(locale, i18n.MsgMemoryRevisionNotFound))
	case errors.Is(err, memoryguard.ErrRevisionForbidden):
		writeError(w, http.StatusForbidden, protocol.ErrUnauthorized, i18n.T(locale, i18n.MsgMemoryRevisionForbidden))
	case errors.Is(err, memoryguard.ErrRevisionNoop):
		writeError(w, http.StatusConflict, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionNoop))
	case errors.Is(err, memoryguard.ErrRevisionConflict):
		writeError(w, http.StatusConflict, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionConflict))
	case errors.Is(err, memoryguard.ErrRevisionNotUndoable):
		writeError(w, http.StatusConflict, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgMemoryRevisionNotUndoable))
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "path": rev.Path, "user_id": rev.UserID})
	}
}
