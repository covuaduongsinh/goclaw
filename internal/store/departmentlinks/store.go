// Package departmentlinks wraps a store.AgentLinkStore so that delegation reach
// derived from agent departments (see internal/departments) is visible to every
// runtime consumer of the link store: the delegate tool, system-prompt builders and
// the orchestration endpoint.
//
// Only the read paths used at runtime are decorated (CanDelegate, GetLinkBetween,
// DelegateTargets, Search*). CRUD and ListLinksFrom/To are passed through, so the
// links UI keeps showing explicit links only.
package departmentlinks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DefaultTTL bounds how stale derived reach may be after an agent edit that did not
// go through the departments API (which calls Invalidate directly).
const DefaultTTL = 15 * time.Second

const (
	loadTimeout        = 5 * time.Second
	derivedMaxParallel = 3 // MaxConcurrent value reported on synthesized links
	statusActive       = "active"
)

// Store decorates a store.AgentLinkStore with department-derived edges.
type Store struct {
	store.AgentLinkStore
	agents  store.AgentCRUDStore
	configs store.SystemConfigStore
	ttl     time.Duration

	mu    sync.Mutex
	snaps map[uuid.UUID]*snapshot
}

var _ store.AgentLinkStore = (*Store)(nil)

// Wrap returns inner decorated with department reach. When agents is nil the inner
// store is returned unchanged. configs may be nil (policy defaults to chiefs).
func Wrap(inner store.AgentLinkStore, agents store.AgentCRUDStore, configs store.SystemConfigStore) store.AgentLinkStore {
	if inner == nil || agents == nil {
		return inner
	}
	return &Store{
		AgentLinkStore: inner,
		agents:         agents,
		configs:        configs,
		ttl:            DefaultTTL,
		snaps:          make(map[uuid.UUID]*snapshot),
	}
}

// snapshot is one tenant's department view at a point in time.
type snapshot struct {
	at       time.Time
	resolver *departments.Resolver
	agents   map[string]store.AgentData // by agent UUID string; active agents only
	inUse    bool                       // at least one agent has a department
}

// Invalidate drops the cached snapshot of a tenant (or all tenants if tenantID is Nil).
func (s *Store) Invalidate(tenantID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tenantID == uuid.Nil {
		s.snaps = make(map[uuid.UUID]*snapshot)
		return
	}
	delete(s.snaps, tenantID)
}

// Snapshot returns the tenant's resolver, agents and whether departments are in use.
func (s *Store) Snapshot(ctx context.Context, tenantID uuid.UUID) (*departments.Resolver, map[string]store.AgentData, error) {
	snap, err := s.load(tenantID)
	if err != nil {
		return nil, nil, err
	}
	return snap.resolver, snap.agents, nil
}

func (s *Store) load(tenantID uuid.UUID) (*snapshot, error) {
	s.mu.Lock()
	if sn, ok := s.snaps[tenantID]; ok && time.Since(sn.at) < s.ttl {
		s.mu.Unlock()
		return sn, nil
	}
	s.mu.Unlock()

	// Fresh context scoped to exactly this tenant: never inherit a cross-tenant ctx.
	ctx, cancel := context.WithTimeout(store.WithTenantID(context.Background(), tenantID), loadTimeout)
	defer cancel()

	list, err := s.agents.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("departments: list agents: %w", err)
	}
	policy, err := LoadPolicy(ctx, s.configs)
	if err != nil {
		return nil, fmt.Errorf("departments: load policy: %w", err)
	}
	sn := &snapshot{at: time.Now(), agents: make(map[string]store.AgentData, len(list))}
	members := MembersFromAgents(list)
	for _, a := range list {
		if a.Status != statusActive {
			continue
		}
		sn.agents[a.ID.String()] = a
	}
	for _, m := range members {
		if m.Department != "" {
			sn.inUse = true
			break
		}
	}
	sn.resolver = departments.NewResolver(members, policy)

	s.mu.Lock()
	s.snaps[tenantID] = sn
	s.mu.Unlock()
	return sn, nil
}

// snapshotFor finds the tenant snapshot relevant to agentID. Returns nil when
// departments are unused for that tenant or anything fails (callers then fall back
// to explicit links only, never to a wider reach).
func (s *Store) snapshotFor(ctx context.Context, agentID uuid.UUID) *snapshot {
	tenantID := uuid.Nil
	if !store.IsCrossTenant(ctx) {
		tenantID = store.TenantIDFromContext(ctx)
		if tenantID == uuid.Nil {
			return nil // same fail-closed contract as the base link store: no tenant, no access
		}
	}
	if tenantID == uuid.Nil {
		a, err := s.agents.GetByIDUnscoped(ctx, agentID)
		if err != nil || a == nil {
			return nil
		}
		tenantID = a.TenantID
	}
	sn, err := s.load(tenantID)
	if err != nil {
		slog.Warn("departments: load snapshot failed; using explicit links only", "tenant", tenantID, "error", err)
		return nil
	}
	if !sn.inUse {
		return nil
	}
	return sn
}

// derivedLink synthesizes the link "from may delegate to to" as AgentLinkData.
func derivedLink(from, to store.AgentData) store.AgentLinkData {
	return store.AgentLinkData{
		SourceAgentID:     from.ID,
		TargetAgentID:     to.ID,
		Direction:         store.LinkDirectionOutbound,
		Description:       to.Frontmatter, // prompt builders read Description
		MaxConcurrent:     derivedMaxParallel,
		Status:            store.LinkStatusActive,
		CreatedBy:         "departments",
		SourceAgentKey:    from.AgentKey,
		SourceDisplayName: from.DisplayName,
		SourceEmoji:       from.Emoji,
		TargetAgentKey:    to.AgentKey,
		TargetDisplayName: to.DisplayName,
		TargetEmoji:       to.Emoji,
		TargetDescription: to.Frontmatter,
	}
}

// derivedTargets lists the department-derived links out of fromID.
func (s *Store) derivedTargets(sn *snapshot, fromID uuid.UUID) []store.AgentLinkData {
	from, ok := sn.agents[fromID.String()]
	if !ok {
		return nil
	}
	var out []store.AgentLinkData
	for _, m := range sn.resolver.Targets(from.ID.String()) {
		if to, ok := sn.agents[m.ID]; ok {
			out = append(out, derivedLink(from, to))
		}
	}
	return out
}

// CanDelegate: explicit link first, then department reach.
func (s *Store) CanDelegate(ctx context.Context, fromAgentID, toAgentID uuid.UUID) (bool, error) {
	ok, err := s.AgentLinkStore.CanDelegate(ctx, fromAgentID, toAgentID)
	if err != nil || ok {
		return ok, err
	}
	if sn := s.snapshotFor(ctx, fromAgentID); sn != nil {
		return sn.resolver.Allows(fromAgentID.String(), toAgentID.String()), nil
	}
	return false, nil
}

// GetLinkBetween: explicit link first, then a synthesized department link.
func (s *Store) GetLinkBetween(ctx context.Context, fromAgentID, toAgentID uuid.UUID) (*store.AgentLinkData, error) {
	link, err := s.AgentLinkStore.GetLinkBetween(ctx, fromAgentID, toAgentID)
	if err != nil || link != nil {
		return link, err
	}
	sn := s.snapshotFor(ctx, fromAgentID)
	if sn == nil || !sn.resolver.Allows(fromAgentID.String(), toAgentID.String()) {
		return nil, nil
	}
	from, to := sn.agents[fromAgentID.String()], sn.agents[toAgentID.String()]
	d := derivedLink(from, to)
	return &d, nil
}

// DelegateTargets: explicit targets plus department-derived ones (explicit wins).
func (s *Store) DelegateTargets(ctx context.Context, fromAgentID uuid.UUID) ([]store.AgentLinkData, error) {
	base, err := s.AgentLinkStore.DelegateTargets(ctx, fromAgentID)
	if err != nil {
		return base, err
	}
	sn := s.snapshotFor(ctx, fromAgentID)
	if sn == nil {
		return base, nil
	}
	return mergeTargets(base, s.derivedTargets(sn, fromAgentID), 0, nil), nil
}

// SearchDelegateTargets: ranked explicit matches first, then derived targets that
// match the query by key, name or description.
func (s *Store) SearchDelegateTargets(ctx context.Context, fromAgentID uuid.UUID, query string, limit int) ([]store.AgentLinkData, error) {
	base, err := s.AgentLinkStore.SearchDelegateTargets(ctx, fromAgentID, query, limit)
	if err != nil {
		return base, err
	}
	sn := s.snapshotFor(ctx, fromAgentID)
	if sn == nil {
		return base, nil
	}
	if limit <= 0 {
		limit = 5
	}
	words := strings.Fields(strings.ToLower(query))
	match := func(l store.AgentLinkData) bool {
		hay := strings.ToLower(l.TargetAgentKey + " " + l.TargetDisplayName + " " + l.TargetDescription)
		for _, w := range words {
			if strings.Contains(hay, w) {
				return true
			}
		}
		return false
	}
	return mergeTargets(base, s.derivedTargets(sn, fromAgentID), limit, match), nil
}

// SearchDelegateTargetsByEmbedding: derived targets have no per-link ranking
// signal here, so they are appended unranked after the explicit matches.
func (s *Store) SearchDelegateTargetsByEmbedding(ctx context.Context, fromAgentID uuid.UUID, embedding []float32, limit int) ([]store.AgentLinkData, error) {
	base, err := s.AgentLinkStore.SearchDelegateTargetsByEmbedding(ctx, fromAgentID, embedding, limit)
	if err != nil {
		return base, err
	}
	sn := s.snapshotFor(ctx, fromAgentID)
	if sn == nil {
		return base, nil
	}
	if limit <= 0 {
		limit = 5
	}
	return mergeTargets(base, s.derivedTargets(sn, fromAgentID), limit, nil), nil
}

// mergeTargets appends derived links whose target key is not already in base. With
// limit > 0 the result is capped and base order is preserved; otherwise the full
// list is sorted by target key like the SQL implementations.
func mergeTargets(base, derived []store.AgentLinkData, limit int, filter func(store.AgentLinkData) bool) []store.AgentLinkData {
	seen := make(map[string]struct{}, len(base))
	for _, l := range base {
		seen[l.TargetAgentKey] = struct{}{}
	}
	out := base
	for _, d := range derived {
		if _, dup := seen[d.TargetAgentKey]; dup {
			continue
		}
		if filter != nil && !filter(d) {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, d)
	}
	if limit <= 0 {
		sort.SliceStable(out, func(i, j int) bool { return out[i].TargetAgentKey < out[j].TargetAgentKey })
	}
	return out
}

// HandoffHint explains, for the delegate tool, why from may not hand work to to and
// whom to ask instead. Empty when departments do not apply to this pair.
func (s *Store) HandoffHint(ctx context.Context, fromAgentID, toAgentID uuid.UUID) string {
	sn := s.snapshotFor(ctx, fromAgentID)
	if sn == nil {
		return ""
	}
	from, to := fromAgentID.String(), toAgentID.String()
	ok, wall := sn.resolver.Check(from, to)
	if ok || wall == departments.WallNone || wall == departments.WallNoDepartment {
		return ""
	}
	msg := fmt.Sprintf("Department rule %q stops this hand-off (%s).", sn.resolver.Policy().Reach, wall)
	hand := sn.resolver.Handoff(from, to)
	if len(hand) == 0 {
		return msg
	}
	keys := make([]string, 0, len(hand))
	for _, h := range hand {
		keys = append(keys, h.Key)
	}
	return msg + " Delegate to " + strings.Join(keys, " or ") + " instead; they can pass the work on."
}

// LoadPolicy reads the tenant's department policy from system_configs. A missing
// key means "default"; any other read error is returned so callers fail closed
// (derived reach is dropped) instead of silently loosening a stored policy.
// configs may be nil.
func LoadPolicy(ctx context.Context, configs store.SystemConfigStore) (departments.Policy, error) {
	policy := departments.Policy{Reach: departments.DefaultReach}
	if configs == nil {
		return policy, nil
	}
	v, err := configs.Get(ctx, departments.ConfigKeyReach)
	switch {
	case err == nil:
		if r := departments.Reach(strings.TrimSpace(v)); r.Valid() {
			policy.Reach = r
		}
	case !errors.Is(err, store.ErrSystemConfigNotFound):
		return policy, err
	}
	v, err = configs.Get(ctx, departments.ConfigKeyBlocked)
	switch {
	case err == nil:
		policy.Blocked = departments.ParseBlocked(v)
	case !errors.Is(err, store.ErrSystemConfigNotFound):
		return policy, err
	}
	return policy, nil
}

// MembersFromAgents converts active agents into resolver members (inactive agents
// are skipped; open agents are marked untargetable).
func MembersFromAgents(list []store.AgentData) []departments.Member {
	members := make([]departments.Member, 0, len(list))
	for _, a := range list {
		if a.Status != statusActive {
			continue
		}
		as := departments.ParseAssignment(a.OtherConfig)
		members = append(members, departments.Member{
			ID: a.ID.String(), Key: a.AgentKey,
			Department: as.Department, IsChief: as.IsChief, Managed: as.Managed,
			Untargetable: a.AgentType == store.AgentTypeOpen,
		})
	}
	return members
}
