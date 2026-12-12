// Package departmentsvc implements the department map / assign / policy operations
// shared by the WS (departments.*) and HTTP (/v1/departments) handlers.
package departmentsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/agent"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/departmentlinks"
	"github.com/nextlevelbuilder/goclaw/pkg/protocol"
)

// resolveAgentInfo returns agent data for an agent_key or UUID.
func resolveAgentInfo(ctx context.Context, agents store.AgentStore, keyOrID string) (*store.AgentData, error) {
	if id, err := uuid.Parse(keyOrID); err == nil {
		return agents.GetByID(ctx, id)
	}
	return agents.GetByKey(ctx, keyOrID)
}

// Service implements the department map/assign/policy operations.
type Service struct {
	agents  store.AgentStore
	links   store.AgentLinkStore
	configs store.SystemConfigStore
	router  *agent.Router
	msgBus  *bus.MessageBus
}

// New wires the service. router and msgBus may be nil.
func New(agents store.AgentStore, links store.AgentLinkStore, configs store.SystemConfigStore, router *agent.Router, msgBus *bus.MessageBus) *Service {
	return &Service{agents: agents, links: links, configs: configs, router: router, msgBus: msgBus}
}

// Policy is the wire form of the tenant policy.
type Policy struct {
	Reach   string      `json:"reach"`
	Blocked [][2]string `json:"blocked,omitempty"`
}

// Assignment assigns one agent (by agent_key or UUID) to a department.
type Assignment struct {
	Agent              string   `json:"agent"`
	Department         string   `json:"department"`
	IsChief            bool     `json:"isChief"`
	ManagedDepartments []string `json:"managedDepartments,omitempty"`
}

// AssignParams is the departments.assign request. With Replace, agents
// that are not listed leave the department model (declarative apply).
type AssignParams struct {
	Assignments []Assignment `json:"assignments"`
	Replace     bool         `json:"replace,omitempty"`
	Policy      *Policy      `json:"policy,omitempty"`
}

type inputError struct{ msg string }

func (e *inputError) Error() string { return e.msg }

// IsInputError reports whether err is a caller mistake (maps to 400).
func IsInputError(err error) bool {
	var e *inputError
	return errors.As(err, &e)
}

func inputErr(format string, args ...any) error {
	return &inputError{msg: fmt.Sprintf(format, args...)}
}

// Member is one agent inside a department card.
type Member struct {
	AgentKey    string   `json:"agentKey"`
	AgentID     string   `json:"agentId"`
	DisplayName string   `json:"displayName"`
	Emoji       string   `json:"emoji,omitempty"`
	AgentType   string   `json:"agentType"`
	IsChief     bool     `json:"isChief"`
	Managed     []string `json:"managedDepartments,omitempty"`
}

// Card groups members under one department name.
type Card struct {
	Name    string   `json:"name"`
	Chiefs  []string `json:"chiefs"` // agent_keys in charge (own first)
	Members []Member `json:"members"`
}

// Edge is one derived hand-off permission, by agent_key.
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// MapResult is the departments.map response.
type MapResult struct {
	Policy      Policy   `json:"policy"`
	Departments []Card   `json:"departments"`
	Unassigned  []Member `json:"unassigned"`
	Edges       []Edge   `json:"edges"`
	EdgeCount   int      `json:"edgeCount"`
}

func (s *Service) tenantID(ctx context.Context) uuid.UUID {
	return store.TenantIDFromContext(ctx)
}

func (s *Service) invalidate(ctx context.Context, keys []string) {
	if inv, ok := s.links.(interface{ Invalidate(uuid.UUID) }); ok {
		inv.Invalidate(s.tenantID(ctx))
	}
	if s.router != nil {
		if tid := s.tenantID(ctx); tid != uuid.Nil {
			s.router.InvalidateTenant(tid) // only this tenant's cached agents
		} else {
			for _, k := range keys {
				s.router.InvalidateAgent(k)
			}
		}
	}
	if s.msgBus != nil {
		s.msgBus.Broadcast(bus.Event{
			Name:    protocol.EventCacheInvalidate,
			Payload: bus.CacheInvalidatePayload{Kind: bus.CacheKindAgent},
		})
	}
}

func (s *Service) readPolicy(ctx context.Context) (departments.Policy, error) {
	return departmentlinks.LoadPolicy(ctx, s.configs)
}

// Map computes the current department map and derived edges (uncached, exact).
func (s *Service) Map(ctx context.Context) (*MapResult, error) {
	list, err := s.agents.List(ctx, "")
	if err != nil {
		return nil, err
	}
	policy, err := s.readPolicy(ctx)
	if err != nil {
		return nil, err
	}
	res := &MapResult{
		Policy:      Policy{Reach: string(policy.Reach), Blocked: policy.Blocked},
		Departments: []Card{},
		Unassigned:  []Member{},
		Edges:       []Edge{},
	}
	byID := make(map[string]store.AgentData, len(list))
	for _, a := range list {
		byID[a.ID.String()] = a
	}
	resolver := departments.NewResolver(departmentlinks.MembersFromAgents(list), policy)

	cards := map[string]*Card{}
	for _, a := range list {
		if a.Status != "active" {
			continue
		}
		as := departments.ParseAssignment(a.OtherConfig)
		dm := Member{
			AgentKey: a.AgentKey, AgentID: a.ID.String(), DisplayName: a.DisplayName, Emoji: a.Emoji,
			AgentType: a.AgentType, IsChief: as.IsChief, Managed: as.Managed,
		}
		if as.Department == "" {
			res.Unassigned = append(res.Unassigned, dm)
			continue
		}
		c := cards[as.Department]
		if c == nil {
			c = &Card{Name: as.Department, Chiefs: []string{}}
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
		res.Edges = append(res.Edges, Edge{From: byID[e.From].AgentKey, To: byID[e.To].AgentKey})
	}
	res.EdgeCount = len(res.Edges)
	return res, nil
}

func validatePolicy(p Policy) error {
	if p.Reach != "" && !departments.Reach(p.Reach).Valid() {
		return inputErr("reach must be open, chiefs or closed")
	}
	for i, b := range p.Blocked {
		if strings.TrimSpace(b[0]) == "" || strings.TrimSpace(b[1]) == "" {
			return inputErr("blocked[%d]: both department names are required", i)
		}
	}
	return nil
}

// SetPolicy stores the tenant policy. Omitted fields are left unchanged: an empty
// Reach keeps the stored reach, a nil Blocked keeps the stored list, and an explicit
// empty Blocked list clears it.
func (s *Service) SetPolicy(ctx context.Context, p Policy) error {
	if s.configs == nil {
		return fmt.Errorf("%s", i18n.T(store.LocaleFromContext(ctx), i18n.MsgDepartmentsNotConfigured))
	}
	if err := validatePolicy(p); err != nil {
		return err
	}
	// Whatever happens below, cached snapshots must not outlive a partial write.
	defer s.invalidate(ctx, s.allActiveKeys(ctx))
	if p.Reach != "" {
		if err := s.configs.Set(ctx, departments.ConfigKeyReach, p.Reach); err != nil {
			return err
		}
	}
	if p.Blocked != nil {
		if len(p.Blocked) == 0 {
			if err := s.configs.Delete(ctx, departments.ConfigKeyBlocked); err != nil {
				return err
			}
		} else {
			raw, err := json.Marshal(p.Blocked)
			if err != nil {
				return err
			}
			if err := s.configs.Set(ctx, departments.ConfigKeyBlocked, string(raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) allActiveKeys(ctx context.Context) []string {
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
	Updated int        `json:"updated"`
	Cleared int        `json:"cleared"`
	Map     *MapResult `json:"map"`
}

// Assign applies department assignments (and optionally the policy). All inputs are
// validated before any write.
func (s *Service) Assign(ctx context.Context, p AssignParams) (*AssignResult, error) {
	type change struct {
		ag    store.AgentData
		new   departments.Assignment
		clear bool
	}
	if p.Policy != nil {
		if err := validatePolicy(*p.Policy); err != nil {
			return nil, err
		}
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
		if len(a.ManagedDepartments) > 0 && !a.IsChief {
			return nil, inputErr("assignments[%d]: %q manages departments but is not a Chief", i, ref)
		}
		if a.IsChief && ag.AgentType == store.AgentTypeOpen {
			return nil, inputErr("assignments[%d]: %q is an open agent and cannot be a Chief (open agents cannot receive delegations)", i, ref)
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
	// Writes are sequential (no transaction): even on a partial failure the caches
	// of whatever was written must be dropped.
	defer func() { s.invalidate(ctx, append(touched, s.allActiveKeys(ctx)...)) }()
	for _, c := range changes {
		merged, err := departments.MergeAssignment(c.ag.OtherConfig, c.new)
		if err != nil {
			return nil, fmt.Errorf("agent %q: %w", c.ag.AgentKey, err)
		}
		if sameJSON(merged, c.ag.OtherConfig) {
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
	m, err := s.Map(ctx)
	if err != nil {
		return nil, err
	}
	return &AssignResult{Updated: updated, Cleared: cleared, Map: m}, nil
}

// sameJSON compares two JSON documents semantically (JSONB re-serialises with
// different spacing and key order, so byte equality never matches).
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil {
		return false
	}
	if len(b) == 0 {
		b = json.RawMessage("{}")
	}
	if json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
