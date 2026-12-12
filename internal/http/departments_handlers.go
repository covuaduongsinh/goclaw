package http

import (
	"encoding/json"
	"net/http"

	"github.com/nextlevelbuilder/goclaw/internal/departmentsvc"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// DepartmentsHandler serves the department + Chief delegation-reach model over HTTP.
// It mirrors the departments.* WS methods.
//
//	GET /v1/departments          departments, Chiefs, policy and derived edges
//	PUT /v1/departments          bulk assign (body = departments.assign params)
//	PUT /v1/departments/policy   set the policy (body = {"reach","blocked"})
//
// Departments live in tenant-scoped data (agents.other_config, system_configs per
// tenant), so writes require a tenant admin.
type DepartmentsHandler struct {
	svc     *departmentsvc.Service
	tenants store.TenantStore
}

func NewDepartmentsHandler(svc *departmentsvc.Service, tenants store.TenantStore) *DepartmentsHandler {
	return &DepartmentsHandler{svc: svc, tenants: tenants}
}

func (h *DepartmentsHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/departments", requireAuth("", h.handleMap))
	mux.HandleFunc("PUT /v1/departments", requireAuth(permissions.RoleAdmin, h.handleAssign))
	mux.HandleFunc("PUT /v1/departments/policy", requireAuth(permissions.RoleAdmin, h.handlePolicy))
}

func (h *DepartmentsHandler) handleMap(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.Map(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, protocol.ErrInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *DepartmentsHandler) handleAssign(w http.ResponseWriter, r *http.Request) {
	if !requireTenantAdmin(w, r, h.tenants) {
		return
	}
	locale := store.LocaleFromContext(r.Context())
	var params departmentsvc.AssignParams
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&params); err != nil {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidJSON))
		return
	}
	if params.Policy != nil && params.Policy.Reach != "" && !validReach(params.Policy.Reach) {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidReach))
		return
	}
	res, err := h.svc.Assign(r.Context(), params)
	if err != nil {
		status := http.StatusInternalServerError
		if departmentsvc.IsInputError(err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, protocol.ErrInvalidRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *DepartmentsHandler) handlePolicy(w http.ResponseWriter, r *http.Request) {
	if !requireTenantAdmin(w, r, h.tenants) {
		return
	}
	locale := store.LocaleFromContext(r.Context())
	var p departmentsvc.Policy
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidJSON))
		return
	}
	if p.Reach != "" && !validReach(p.Reach) {
		writeError(w, http.StatusBadRequest, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidReach))
		return
	}
	if err := h.svc.SetPolicy(r.Context(), p); err != nil {
		writeError(w, http.StatusInternalServerError, protocol.ErrInternal, err.Error())
		return
	}
	res, err := h.svc.Map(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func validReach(r string) bool {
	switch r {
	case "open", "chiefs", "closed":
		return true
	}
	return false
}
