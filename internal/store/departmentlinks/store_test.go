package departmentlinks

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type fakeLinks struct {
	store.AgentLinkStore
	explicit []store.AgentLinkData // returned by DelegateTargets
}

func (f *fakeLinks) CanDelegate(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}
func (f *fakeLinks) GetLinkBetween(_ context.Context, from, to uuid.UUID) (*store.AgentLinkData, error) {
	for _, l := range f.explicit {
		if l.SourceAgentID == from && l.TargetAgentID == to {
			c := l
			return &c, nil
		}
	}
	return nil, nil
}
func (f *fakeLinks) DelegateTargets(context.Context, uuid.UUID) ([]store.AgentLinkData, error) {
	return append([]store.AgentLinkData(nil), f.explicit...), nil
}
func (f *fakeLinks) SearchDelegateTargets(context.Context, uuid.UUID, string, int) ([]store.AgentLinkData, error) {
	return nil, nil
}
func (f *fakeLinks) SearchDelegateTargetsByEmbedding(context.Context, uuid.UUID, []float32, int) ([]store.AgentLinkData, error) {
	return nil, nil
}

type fakeAgents struct {
	store.AgentCRUDStore
	list  []store.AgentData
	lists int
}

func (f *fakeAgents) List(ctx context.Context, _ string) ([]store.AgentData, error) {
	f.lists++
	// emulate tenant scoping: only the context tenant's agents
	tid := store.TenantIDFromContext(ctx)
	var out []store.AgentData
	for _, a := range f.list {
		if a.TenantID == tid {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeAgents) GetByIDUnscoped(_ context.Context, id uuid.UUID) (*store.AgentData, error) {
	for _, a := range f.list {
		if a.ID == id {
			c := a
			return &c, nil
		}
	}
	return nil, store.ErrSystemConfigNotFound
}

type fakeConfigs struct {
	store.SystemConfigStore
	vals map[string]string
	fail error
}

func (f *fakeConfigs) Get(_ context.Context, k string) (string, error) {
	if f.fail != nil {
		return "", f.fail
	}
	if v, ok := f.vals[k]; ok {
		return v, nil
	}
	return "", store.ErrSystemConfigNotFound
}

func agent(tenant uuid.UUID, key, dept string, chief bool) store.AgentData {
	cfg, _ := json.Marshal(map[string]any{"department": dept, "is_chief": chief})
	if dept == "" {
		cfg = nil
	}
	return store.AgentData{
		BaseModel: store.BaseModel{ID: uuid.New()},
		TenantID:  tenant, AgentKey: key, DisplayName: strings.ToUpper(key),
		Frontmatter: "role of " + key, Status: "active", OtherConfig: cfg,
	}
}

type env struct {
	st     *Store
	agents *fakeAgents
	links  *fakeLinks
	byKey  map[string]store.AgentData
	ctx    context.Context
}

func setup(t *testing.T, reach string, extra ...store.AgentData) *env {
	t.Helper()
	tenant := uuid.New()
	list := []store.AgentData{
		agent(tenant, "cos-tong", "Ban", true),
		agent(tenant, "cos-cn", "CN", true),
		agent(tenant, "dev", "CN", false),
		agent(tenant, "cos-vh", "VH", true),
		agent(tenant, "cskh", "VH", false),
		agent(tenant, "assistant", "", false),
	}
	list = append(list, extra...)
	byKey := map[string]store.AgentData{}
	for _, a := range list {
		byKey[a.AgentKey] = a
	}
	fa := &fakeAgents{list: list}
	fl := &fakeLinks{}
	vals := map[string]string{}
	if reach != "" {
		vals["departments.reach"] = reach
	}
	s := Wrap(fl, fa, &fakeConfigs{vals: vals}).(*Store)
	return &env{st: s, agents: fa, links: fl, byKey: byKey, ctx: store.WithTenantID(context.Background(), tenant)}
}

func (e *env) id(k string) uuid.UUID { return e.byKey[k].ID }

func TestDerivedTargetsAndLinkBetween(t *testing.T) {
	e := setup(t, "")
	targets, err := e.st.DelegateTargets(e.ctx, e.id("dev"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, l := range targets {
		keys = append(keys, l.TargetAgentKey)
	}
	if got := strings.Join(keys, ","); got != "cos-cn" {
		t.Fatalf("dev targets = %q, want cos-cn only", got)
	}
	if targets[0].TargetDescription != "role of cos-cn" || targets[0].SourceAgentKey != "dev" {
		t.Errorf("synthesized link = %+v", targets[0])
	}
	if l, _ := e.st.GetLinkBetween(e.ctx, e.id("dev"), e.id("cos-cn")); l == nil || l.Status != store.LinkStatusActive {
		t.Errorf("dev->cos-cn link = %+v", l)
	}
	if l, _ := e.st.GetLinkBetween(e.ctx, e.id("dev"), e.id("cskh")); l != nil {
		t.Errorf("dev->cskh must not be reachable under chiefs, got %+v", l)
	}
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("cos-cn"), e.id("cos-vh")); !ok {
		t.Error("Chief<->Chief must be allowed")
	}
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("assistant"), e.id("dev")); ok {
		t.Error("agent without department must stay isolated")
	}
	if tg, _ := e.st.DelegateTargets(e.ctx, e.id("assistant")); len(tg) != 0 {
		t.Errorf("assistant targets = %d", len(tg))
	}
}

func TestExplicitLinksMergedWithoutDuplicates(t *testing.T) {
	e := setup(t, "")
	e.links.explicit = []store.AgentLinkData{
		{SourceAgentID: e.id("dev"), TargetAgentID: e.id("cos-cn"), TargetAgentKey: "cos-cn", Description: "explicit"},
		{SourceAgentID: e.id("dev"), TargetAgentID: e.id("assistant"), TargetAgentKey: "assistant"},
	}
	targets, _ := e.st.DelegateTargets(e.ctx, e.id("dev"))
	if len(targets) != 2 {
		t.Fatalf("targets = %d, want 2 (explicit cos-cn + assistant; no duplicate)", len(targets))
	}
	if targets[0].TargetAgentKey != "assistant" || targets[1].Description != "explicit" {
		t.Errorf("order/explicit-wins failed: %+v", targets)
	}
	if l, _ := e.st.GetLinkBetween(e.ctx, e.id("dev"), e.id("assistant")); l == nil {
		t.Error("explicit exception to a department-less agent must still work")
	}
}

func TestPolicyFromSystemConfigAndCacheInvalidation(t *testing.T) {
	e := setup(t, "closed")
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("cos-cn"), e.id("cos-vh")); ok {
		t.Error("closed policy must block Chief<->Chief")
	}
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("dev"), e.id("cos-cn")); !ok {
		t.Error("closed policy still allows the same department")
	}
	lists := e.agents.lists
	_, _ = e.st.CanDelegate(e.ctx, e.id("dev"), e.id("cos-cn"))
	if e.agents.lists != lists {
		t.Error("snapshot must be cached between calls")
	}
	e.st.configs.(*fakeConfigs).vals["departments.reach"] = "open"
	e.st.Invalidate(store.TenantIDFromContext(e.ctx))
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("dev"), e.id("cskh")); !ok {
		t.Error("open policy after Invalidate must allow any department member")
	}
}

func TestUnusedTenantIsPassThrough(t *testing.T) {
	tenant := uuid.New()
	a := agent(tenant, "a", "", false)
	b := agent(tenant, "b", "", false)
	fa := &fakeAgents{list: []store.AgentData{a, b}}
	s := Wrap(&fakeLinks{}, fa, nil)
	ctx := store.WithTenantID(context.Background(), tenant)
	if ok, _ := s.CanDelegate(ctx, a.ID, b.ID); ok {
		t.Error("no departments and no link: must stay denied")
	}
}

func TestCrossTenantContextResolvesTenantFromAgent(t *testing.T) {
	e := setup(t, "")
	ctx := store.WithCrossTenant(context.Background())
	if ok, _ := e.st.CanDelegate(ctx, e.id("dev"), e.id("cos-cn")); !ok {
		t.Error("cross-tenant ctx must resolve the agent's own tenant")
	}
}

func TestInactiveAgentsAreNotTargets(t *testing.T) {
	tenant := uuid.New()
	inactive := agent(tenant, "old", "CN", false)
	inactive.Status = "inactive"
	e := setup(t, "")
	_ = inactive
	e.agents.list = append(e.agents.list, func() store.AgentData { x := inactive; x.TenantID = store.TenantIDFromContext(e.ctx); return x }())
	e.byKey["old"] = e.agents.list[len(e.agents.list)-1]
	e.st.Invalidate(uuid.Nil)
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("dev"), e.id("old")); ok {
		t.Error("inactive agents must not be reachable")
	}
}

func TestHandoffHint(t *testing.T) {
	e := setup(t, "")
	h := e.st.HandoffHint(e.ctx, e.id("dev"), e.id("cskh"))
	if !strings.Contains(h, "cos-cn") || !strings.Contains(h, "through-own-chief") {
		t.Errorf("hint = %q", h)
	}
	if h := e.st.HandoffHint(e.ctx, e.id("dev"), e.id("assistant")); h != "" {
		t.Errorf("no hint for department-less target, got %q", h)
	}
	if h := e.st.HandoffHint(e.ctx, e.id("dev"), e.id("cos-cn")); h != "" {
		t.Errorf("no hint when allowed, got %q", h)
	}
}

func TestSearchAppendsMatchingDerived(t *testing.T) {
	e := setup(t, "")
	got, _ := e.st.SearchDelegateTargets(e.ctx, e.id("cos-cn"), "dev", 5)
	if len(got) != 1 || got[0].TargetAgentKey != "dev" {
		t.Fatalf("search = %+v", got)
	}
	got, _ = e.st.SearchDelegateTargetsByEmbedding(e.ctx, e.id("cos-cn"), []float32{1}, 2)
	if len(got) != 2 {
		t.Errorf("embedding fallback should fill up to limit, got %d", len(got))
	}
}

func TestPolicyReadErrorFailsClosed(t *testing.T) {
	e := setup(t, "open")
	e.st.configs.(*fakeConfigs).fail = context.DeadlineExceeded
	e.st.Invalidate(uuid.Nil)
	if ok, _ := e.st.CanDelegate(e.ctx, e.id("dev"), e.id("cos-cn")); ok {
		t.Error("an unreadable policy must drop derived reach, not loosen it")
	}
}

func TestNoTenantContextIsDenied(t *testing.T) {
	e := setup(t, "")
	if ok, _ := e.st.CanDelegate(context.Background(), e.id("dev"), e.id("cos-cn")); ok {
		t.Error("a context without tenant must be denied like the base store")
	}
}
