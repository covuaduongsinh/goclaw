package methods

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/agent"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/gateway"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/departmentlinks"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// DepartmentsMethods handles departments.* RPC methods: the department + Chief model
// that derives agent-to-agent delegation reach (see internal/departments).
type DepartmentsMethods struct {
	svc *DepartmentsService
	bus bus.EventPublisher
}

// NewDepartmentsMethods builds the WS handlers on top of a DepartmentsService.
func NewDepartmentsMethods(svc *DepartmentsService, eventBus bus.EventPublisher) *DepartmentsMethods {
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
	var params DepartmentsAssignParams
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
		if IsDepartmentsInputError(err) {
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
	var params DepartmentsPolicy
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

// ---------------------------------------------------------------------------
// Service (shared by WS and HTTP handlers)
// ---------------------------------------------------------------------------

// DepartmentsService implements the department map/assign/policy operations.
type DepartmentsService struct {
	agents  store.AgentStore
	links   store.AgentLinkStore
	configs store.SystemConfigStore
	router  *agent.Router
	msgBus  *bus.MessageBus
}

// NewDepartmentsService wires the service. router and msgBus may be nil.
func NewDepartmentsService(agents store.AgentStore, links store.AgentLinkStore, configs store.SystemConfigStore, router *agent.Router, msgBus *bus.MessageBus) *DepartmentsService {
	return &DepartmentsService{agents: agents, links: links, configs: configs, router: router, msgBus: msgBus}
}

// DepartmentsPolicy is the wire form of the tenant policy.
type DepartmentsPolicy struct {
	Reach   string      `json:"reach"`
	Blocked [][2]string `json:"blocked,omitempty"`
}

// DepartmentAssignment assigns one agent (by agent_key or UUID) to a department.
type DepartmentAssignment struct {
	Agent              string   `json:"agent"`
	Department         string   `json:"department"`
	IsChief            bool     `json:"isChief"`
	ManagedDepartments []string `json:"managedDepartments,omitempty"`
}

// DepartmentsAssignParams is the departments.assign request. With Replace, agents
// that are not listed leave the department model (declarative apply).
type DepartmentsAssignParams struct {
	Assignments []DepartmentAssignment `json:"assignments"`
	Replace     bool                   `json:"replace,omitempty"`
	Policy      *DepartmentsPolicy     `json:"policy,omitempty"`
}

type departmentInputError struct{ msg string }

func (e *departmentInputError) Error() string { return e.msg }

// IsDepartmentsInputError reports whether err is a caller mistake (maps to 400).
func IsDepartmentsInputError(err error) bool {
	var e *departmentInputError
	return errors.As(err, &e)
}

func inputErr(format string, args ...any) error {
	return &departmentInputError{msg: fmt.Sprintf(format, args...)}
}

// DepartmentMember is one agent inside a department card.
type DepartmentMember struct {
	AgentKey    string   `json:"agentKey"`
	AgentID     string   `json:"agentId"`
	DisplayName string   `json:"displayName"`
	Emoji       string   `json:"emoji,omitempty"`
	AgentType   string   `json:"agentType"`
	IsChief     bool     `json:"isChief"`
	Managed     []string `json:"managedDepartments,omitempty"`
}

// DepartmentCard groups members under one department name.
type DepartmentCard struct {
	Name    string             `json:"name"`
	Chiefs  []string           `json:"chiefs"` // agent_keys in charge (own first)
	Members []DepartmentMember `json:"members"`
}

// DepartmentEdge is one derived hand-off permission, by agent_key.
type DepartmentEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DepartmentsMapResult is the departments.map response.
type DepartmentsMapResult struct {
	Policy      DepartmentsPolicy  `json:"policy"`
	Departments []DepartmentCard   `json:"departments"`
	Unassigned  []DepartmentMember `json:"unassigned"`
	Edges       []DepartmentEdge   `json:"edges"`
	EdgeCount   int                `json:"edgeCount"`
}

func (s *DepartmentsService) tenantID(ctx context.Context) uuid.UUID {
	return store.TenantIDFromContext(ctx)
}

func (s *DepartmentsService) invalidate(ctx context.Context, keys []string) {
	if inv, ok := s.links.(interface{ Invalidate(uuid.UUID) }); ok {
		inv.Invalidate(s.tenantID(ctx))
	}
	if s.router != nil {
		for _, k := range keys {
			s.router.InvalidateAgent(k)
		}
	}
	if s.msgBus != nil {
		s.msgBus.Broadcast(bus.Event{
			Name:    protocol.EventCacheInvalidate,
			Payload: bus.CacheInvalidatePayload{Kind: bus.CacheKindAgent},
		})
	}
}

func (s *DepartmentsService) readPolicy(ctx context.Context) departments.Policy {
	return departmentlinks.LoadPolicy(ctx, s.configs)
}

// Map computes the current department map and derived edges (uncached, exact).
func (s *DepartmentsService) Map(ctx context.Context) (*DepartmentsMapResult, error) {
	list, err := s.agents.List(ctx, "")
	if err != nil {
		return nil, err
	}
	policy := s.readPolicy(ctx)
	res := &DepartmentsMapResult{
		Policy:      DepartmentsPolicy{Reach: string(policy.Reach), Blocked: policy.Blocked},
		Departments: []DepartmentCard{},
		Unassigned:  []DepartmentMember{},
		Edges:       []DepartmentEdge{},
	}
	byID := make(map[string]store.AgentData, len(list))
	for _, a := range list {
		byID[a.ID.String()] = a
	}
	resolver := departments.NewResolver(departmentlinks.MembersFromAgents(list), policy)

	cards := map[string]*DepartmentCard{}
	for _, a := range list {
		if a.Status != "active" {
			continue
		}
		as := departments.ParseAssignment(a.OtherConfig)
		dm := DepartmentMember{
			AgentKey: a.AgentKey, AgentID: a.ID.String(), DisplayName: a.DisplayName, Emoji: a.Emoji,
			AgentType: a.AgentType, IsChief: as.IsChief, Managed: as.Managed,
		}
		if as.Department == "" {
			res.Unassigned = append(res.Unassigned, dm)
			continue
		}
		c := cards[as.Department]
		if c == nil {
			c = &DepartmentCard{Name: as.Department, Chiefs: []string{}}
			cards[as.Department] = c
		}
		c.Members = append(c.Members, dm)
	}
	for name, c := range cards {
		for _, ch := range resolver.Chiefs(name) {
			c.Chiefs = append(c.Chiefs, ch.Key)
		}
		sort.SliceStable(c.Members, func(i, j int) bool {
			if c.Members[i].IsChief != c.Members[j].IsChief {
				return c.Members[i].IsChief
			}
			return c.Members[i].AgentKey < c.Members[j].AgentKey
		})
		res.Departments = append(res.Departments, *c)
	}
	sort.Slice(res.Departments, func(i, j int) bool { return res.Departments[i].Name < res.Departments[j].Name })
	sort.Slice(res.Unassigned, func(i, j int) bool { return res.Unassigned[i].AgentKey < res.Unassigned[j].AgentKey })
	for _, e := range resolver.Edges() {
		res.Edges = append(res.Edges, DepartmentEdge{From: byID[e.From].AgentKey, To: byID[e.To].AgentKey})
	}
	res.EdgeCount = len(res.Edges)
	return res, nil
}

// SetPolicy stores the tenant policy (empty Reach resets to the default).
func (s *DepartmentsService) SetPolicy(ctx context.Context, p DepartmentsPolicy) error {
	if s.configs == nil {
		return fmt.Errorf("%s", i18n.T(store.LocaleFromContext(ctx), i18n.MsgDepartmentsNotConfigured))
	}
	if p.Reach == "" {
		_ = s.configs.Delete(ctx, departments.ConfigKeyReach)
	} else if err := s.configs.Set(ctx, departments.ConfigKeyReach, p.Reach); err != nil {
		return err
	}
	if len(p.Blocked) == 0 {
		_ = s.configs.Delete(ctx, departments.ConfigKeyBlocked)
	} else {
		raw, err := json.Marshal(p.Blocked)
		if err != nil {
			return err
		}
		if err := s.configs.Set(ctx, departments.ConfigKeyBlocked, string(raw)); err != nil {
			return err
		}
	}
	s.invalidate(ctx, s.allActiveKeys(ctx))
	return nil
}

func (s *DepartmentsService) allActiveKeys(ctx context.Context) []string {
	list, err := s.agents.List(ctx, "")
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(list))
	for _, a := range list {
		keys = append(keys, a.AgentKey)
	}
	return keys
}

// AssignResult summarises departments.assign.
type AssignResult struct {
	Updated int                   `json:"updated"`
	Cleared int                   `json:"cleared"`
	Map     *DepartmentsMapResult `json:"map"`
}

// Assign applies department assignments (and optionally the policy). All inputs are
// validated before any write.
func (s *DepartmentsService) Assign(ctx context.Context, p DepartmentsAssignParams) (*AssignResult, error) {
	type change struct {
		ag    store.AgentData
		new   departments.Assignment
		clear bool
	}
	seen := map[uuid.UUID]bool{}
	var changes []change
	for i, a := range p.Assignments {
		ref := strings.TrimSpace(a.Agent)
		if ref == "" {
			return nil, inputErr("assignments[%d].agent is required", i)
		}
		ag, err := resolveAgentInfo(ctx, s.agents, ref)
		if err != nil || ag == nil {
			return nil, inputErr("assignments[%d]: agent %q not found", i, ref)
		}
		if seen[ag.ID] {
			return nil, inputErr("assignments[%d]: agent %q listed twice", i, ref)
		}
		seen[ag.ID] = true
		dept := strings.TrimSpace(a.Department)
		if dept == "" && (a.IsChief || len(a.ManagedDepartments) > 0) {
			return nil, inputErr("assignments[%d]: %q needs a department to be a Chief", i, ref)
		}
		changes = append(changes, change{ag: *ag, new: departments.Assignment{Department: dept, IsChief: a.IsChief, Managed: a.ManagedDepartments}})
	}

	if p.Replace {
		list, err := s.agents.List(ctx, "")
		if err != nil {
			return nil, err
		}
		for _, ag := range list {
			if seen[ag.ID] {
				continue
			}
			if departments.ParseAssignment(ag.OtherConfig).Department != "" {
				changes = append(changes, change{ag: ag, clear: true})
			}
		}
	}

	touched := make([]string, 0, len(changes))
	updated, cleared := 0, 0
	for _, c := range changes {
		merged, err := departments.MergeAssignment(c.ag.OtherConfig, c.new)
		if err != nil {
			return nil, fmt.Errorf("agent %q: %w", c.ag.AgentKey, err)
		}
		if string(merged) == string(c.ag.OtherConfig) {
			continue
		}
		if err := s.agents.Update(ctx, c.ag.ID, map[string]any{"other_config": []byte(merged)}); err != nil {
			return nil, fmt.Errorf("agent %q: %w", c.ag.AgentKey, err)
		}
		touched = append(touched, c.ag.AgentKey)
		updated++
		if c.clear {
			cleared++
		}
	}
	if p.Policy != nil {
		if err := s.SetPolicy(ctx, *p.Policy); err != nil {
			return nil, err
		}
	}
	s.invalidate(ctx, append(touched, s.allActiveKeys(ctx)...))

	m, err := s.Map(ctx)
	if err != nil {
		return nil, err
	}
	return &AssignResult{Updated: updated, Cleared: cleared, Map: m}, nil
}
