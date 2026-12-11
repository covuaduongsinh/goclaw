package methods

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/departments"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type deptAgentStore struct {
	store.AgentStore
	agents map[string]*store.AgentData // by key
	writes int
}

func (f *deptAgentStore) List(context.Context, string) ([]store.AgentData, error) {
	out := make([]store.AgentData, 0, len(f.agents))
	for _, a := range f.agents {
		out = append(out, *a)
	}
	return out, nil
}
func (f *deptAgentStore) GetByKey(_ context.Context, k string) (*store.AgentData, error) {
	if a, ok := f.agents[k]; ok {
		c := *a
		return &c, nil
	}
	return nil, store.ErrSystemConfigNotFound
}
func (f *deptAgentStore) GetByID(_ context.Context, id uuid.UUID) (*store.AgentData, error) {
	for _, a := range f.agents {
		if a.ID == id {
			c := *a
			return &c, nil
		}
	}
	return nil, store.ErrSystemConfigNotFound
}
func (f *deptAgentStore) Update(_ context.Context, id uuid.UUID, u map[string]any) error {
	for _, a := range f.agents {
		if a.ID == id {
			a.OtherConfig = json.RawMessage(u["other_config"].([]byte))
			f.writes++
		}
	}
	return nil
}

type deptConfigs struct {
	store.SystemConfigStore
	m map[string]string
}

func (c *deptConfigs) Get(_ context.Context, k string) (string, error) {
	if v, ok := c.m[k]; ok {
		return v, nil
	}
	return "", store.ErrSystemConfigNotFound
}
func (c *deptConfigs) Set(_ context.Context, k, v string) error { c.m[k] = v; return nil }
func (c *deptConfigs) Delete(_ context.Context, k string) error { delete(c.m, k); return nil }

func newDeptSvc() (*DepartmentsService, *deptAgentStore, *deptConfigs) {
	as := &deptAgentStore{agents: map[string]*store.AgentData{}}
	for _, k := range []string{"cos-tong", "cos-cn", "dev", "qa", "assistant"} {
		as.agents[k] = &store.AgentData{
			BaseModel: store.BaseModel{ID: uuid.New()}, AgentKey: k, Status: "active",
			AgentType: store.AgentTypePredefined, OtherConfig: json.RawMessage(`{"keep":"me"}`),
		}
	}
	cfg := &deptConfigs{m: map[string]string{}}
	return NewDepartmentsService(as, nil, cfg, nil, nil), as, cfg
}

func TestDepartmentsAssignAndMap(t *testing.T) {
	svc, as, _ := newDeptSvc()
	ctx := context.Background()
	res, err := svc.Assign(ctx, DepartmentsAssignParams{Assignments: []DepartmentAssignment{
		{Agent: "cos-tong", Department: "Ban", IsChief: true},
		{Agent: "cos-cn", Department: "CN", IsChief: true},
		{Agent: "dev", Department: "CN"},
		{Agent: "qa", Department: "CN"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 4 || len(res.Map.Departments) != 2 || len(res.Map.Unassigned) != 1 {
		t.Fatalf("assign result = %+v", res)
	}
	// CN: cos-cn,dev,qa all pairs = 6 ; Ban<->cos-cn = 2
	if res.Map.EdgeCount != 8 {
		t.Errorf("edges = %d, want 8", res.Map.EdgeCount)
	}
	if string(as.agents["dev"].OtherConfig) == `{"keep":"me"}` || !json.Valid(as.agents["dev"].OtherConfig) {
		t.Error("other_config not updated")
	}
	var bag map[string]any
	_ = json.Unmarshal(as.agents["dev"].OtherConfig, &bag)
	if bag["keep"] != "me" {
		t.Errorf("unrelated other_config keys must survive: %v", bag)
	}
	// Idempotent: second identical apply writes nothing.
	before := as.writes
	if r, err := svc.Assign(ctx, DepartmentsAssignParams{Assignments: []DepartmentAssignment{
		{Agent: "cos-tong", Department: "Ban", IsChief: true},
		{Agent: "cos-cn", Department: "CN", IsChief: true},
		{Agent: "dev", Department: "CN"},
		{Agent: "qa", Department: "CN"},
	}}); err != nil || r.Updated != 0 || as.writes != before {
		t.Errorf("not idempotent: %+v %v writes %d->%d", r, err, before, as.writes)
	}
}

func TestDepartmentsReplaceClearsOthers(t *testing.T) {
	svc, as, _ := newDeptSvc()
	ctx := context.Background()
	_, _ = svc.Assign(ctx, DepartmentsAssignParams{Assignments: []DepartmentAssignment{
		{Agent: "dev", Department: "CN"}, {Agent: "qa", Department: "CN"},
	}})
	res, err := svc.Assign(ctx, DepartmentsAssignParams{Replace: true, Assignments: []DepartmentAssignment{
		{Agent: "dev", Department: "CN"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Cleared != 1 || departments.ParseAssignment(as.agents["qa"].OtherConfig).Department != "" {
		t.Errorf("qa must be cleared: %+v", res)
	}
	var bag map[string]any
	_ = json.Unmarshal(as.agents["qa"].OtherConfig, &bag)
	if bag["keep"] != "me" {
		t.Error("clearing must keep unrelated keys")
	}
}

func TestDepartmentsAssignValidationWritesNothing(t *testing.T) {
	svc, as, _ := newDeptSvc()
	ctx := context.Background()
	cases := []DepartmentsAssignParams{
		{Assignments: []DepartmentAssignment{{Agent: "dev", Department: "CN"}, {Agent: "ghost", Department: "CN"}}},
		{Assignments: []DepartmentAssignment{{Agent: "dev", Department: "CN"}, {Agent: "dev", Department: "X"}}},
		{Assignments: []DepartmentAssignment{{Agent: "dev", IsChief: true}}},
		{Assignments: []DepartmentAssignment{{Agent: ""}}},
	}
	for i, c := range cases {
		_, err := svc.Assign(ctx, c)
		if err == nil || !IsDepartmentsInputError(err) {
			t.Errorf("case %d: want input error, got %v", i, err)
		}
	}
	if as.writes != 0 {
		t.Errorf("validation failures must not write, writes=%d", as.writes)
	}
}

func TestDepartmentsPolicy(t *testing.T) {
	svc, _, cfg := newDeptSvc()
	ctx := context.Background()
	if err := svc.SetPolicy(ctx, DepartmentsPolicy{Reach: "closed", Blocked: [][2]string{{"A", "B"}}}); err != nil {
		t.Fatal(err)
	}
	m, _ := svc.Map(ctx)
	if m.Policy.Reach != "closed" || len(m.Policy.Blocked) != 1 {
		t.Errorf("policy = %+v", m.Policy)
	}
	if err := svc.SetPolicy(ctx, DepartmentsPolicy{}); err != nil || len(cfg.m) != 0 {
		t.Errorf("empty policy must reset: %v %v", err, cfg.m)
	}
	m, _ = svc.Map(ctx)
	if m.Policy.Reach != "chiefs" {
		t.Errorf("default reach = %q", m.Policy.Reach)
	}
}
