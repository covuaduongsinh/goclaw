package methods

import (
	"context"
	"encoding/json"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/departmentsvc"
	"github.com/nextlevelbuilder/goclaw/internal/gateway"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// DepartmentsMethods handles departments.* RPC methods: the department + Chief model
// that derives agent-to-agent delegation reach (see internal/departments).
type DepartmentsMethods struct {
	svc *departmentsvc.Service
	bus bus.EventPublisher
}

// NewDepartmentsMethods builds the WS handlers on top of a DepartmentsService.
func NewDepartmentsMethods(svc *departmentsvc.Service, eventBus bus.EventPublisher) *DepartmentsMethods {
	return &DepartmentsMethods{svc: svc, bus: eventBus}
}

func (m *DepartmentsMethods) Register(router *gateway.MethodRouter) {
	router.Register(protocol.MethodDepartmentsMap, m.handleMap)
	router.Register(protocol.MethodDepartmentsAssign, m.handleAssign)
	router.Register(protocol.MethodDepartmentsPolicySet, m.handlePolicySet)
}

func (m *DepartmentsMethods) handleMap(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	res, err := m.svc.Map(ctx)
	if err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
		return
	}
	client.SendResponse(protocol.NewOKResponse(req.ID, res))
}

func (m *DepartmentsMethods) handleAssign(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	locale := store.LocaleFromContext(ctx)
	var params departmentsvc.AssignParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidJSON)))
		return
	}
	if params.Policy != nil && params.Policy.Reach != "" && !departments.Reach(params.Policy.Reach).Valid() {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidReach)))
		return
	}
	res, err := m.svc.Assign(ctx, params)
	if err != nil {
		code := protocol.ErrInternal
		if departmentsvc.IsInputError(err) {
			code = protocol.ErrInvalidRequest
		}
		client.SendResponse(protocol.NewErrorResponse(req.ID, code, err.Error()))
		return
	}
	emitAudit(m.bus, client, "departments.assigned", "departments", "")
	client.SendResponse(protocol.NewOKResponse(req.ID, res))
}

func (m *DepartmentsMethods) handlePolicySet(ctx context.Context, client *gateway.Client, req *protocol.RequestFrame) {
	locale := store.LocaleFromContext(ctx)
	var params departmentsvc.Policy
	if err := json.Unmarshal(req.Params, &params); err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidJSON)))
		return
	}
	if params.Reach != "" && !departments.Reach(params.Reach).Valid() {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInvalidRequest, i18n.T(locale, i18n.MsgInvalidReach)))
		return
	}
	if err := m.svc.SetPolicy(ctx, params); err != nil {
		client.SendResponse(protocol.NewErrorResponse(req.ID, protocol.ErrInternal, err.Error()))
		return
	}
	emitAudit(m.bus, client, "departments.policy_set", "departments", "")
	res, err := m.svc.Map(ctx)
	if err != nil {
		client.SendResponse(protocol.NewOKResponse(req.ID, map[string]any{"ok": true}))
		return
	}
	client.SendResponse(protocol.NewOKResponse(req.ID, res))
}
