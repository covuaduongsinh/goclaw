package departments

import (
	"encoding/json"
	"testing"
)

// duongSinh builds the 22-bot Duong Sinh topology: COS tong in its own department,
// 5 departments each with a COS (Chief) and staff, plus 2 standalone bots.
func duongSinh() []Member {
	ms := []Member{{ID: "cos-tong", Department: "Ban điều hành", IsChief: true}}
	add := func(dept, chief string, staff ...string) {
		ms = append(ms, Member{ID: chief, Department: dept, IsChief: true})
		for _, s := range staff {
			ms = append(ms, Member{ID: s, Department: dept})
		}
	}
	add("Công nghệ", "cos-cn", "dev", "ux", "ops", "qa", "re")
	add("Marketing", "cos-mkt", "mkt-so", "mkt-nd", "mkt-giai")
	add("Vận hành", "cos-vh", "cosoTC", "cskh")
	add("Xuất bản", "cos-xb", "bien-tap", "hieu-sach")
	add("Đào tạo", "cos-dt", "data", "tai-lieu")
	ms = append(ms, Member{ID: "co-van"}, Member{ID: "assistant"})
	return ms
}

func TestDuongSinhChiefsMatches90Links(t *testing.T) {
	r := NewResolver(duongSinh(), Policy{Reach: ReachChiefs})
	if got := len(r.Edges()); got != 90 {
		t.Fatalf("edges = %d, want 90 (19 down + 19 up + 20 lateral + 32 peers)", got)
	}
	for _, id := range []string{"co-van", "assistant"} {
		if n := len(r.Targets(id)); n != 0 {
			t.Errorf("%s has %d targets, want 0", id, n)
		}
		if n := len(r.Sources(id)); n != 0 {
			t.Errorf("%s has %d sources, want 0", id, n)
		}
	}
}

func TestChiefsPolicyCases(t *testing.T) {
	r := NewResolver(duongSinh(), Policy{Reach: ReachChiefs})
	cases := []struct {
		from, to string
		want     bool
		wall     Wall
	}{
		{"dev", "qa", true, WallNone},                     // same department
		{"dev", "cos-cn", true, WallNone},                 // staff -> own Chief
		{"cos-cn", "dev", true, WallNone},                 // Chief -> own staff
		{"cos-cn", "cos-mkt", true, WallNone},             // Chief <-> Chief
		{"cos-tong", "cos-cn", true, WallNone},            // orchestrator -> Chief
		{"cos-cn", "cos-tong", true, WallNone},            // Chief -> orchestrator
		{"dev", "cskh", false, WallThroughOwnChief},       // staff across wall
		{"dev", "cos-vh", false, WallThroughOwnChief},     // staff -> other Chief: through own Chief
		{"cos-cn", "cskh", false, WallThroughTheirChief},  // Chief -> other staff
		{"cos-tong", "dev", false, WallThroughTheirChief}, // orchestrator not in charge of dept
		{"dev", "assistant", false, WallNoDepartment},
		{"co-van", "dev", false, WallNoDepartment},
		{"dev", "dev", false, WallNone},
	}
	for _, c := range cases {
		ok, wall := r.Check(c.from, c.to)
		if ok != c.want || wall != c.wall {
			t.Errorf("%s -> %s = (%v,%q), want (%v,%q)", c.from, c.to, ok, wall, c.want, c.wall)
		}
	}
}

func TestManagedDepartmentsLetChiefReachStaff(t *testing.T) {
	ms := duongSinh()
	ms[0].Managed = []string{"Công nghệ", "Marketing"}
	for _, pol := range []Reach{ReachChiefs, ReachClosed} {
		r := NewResolver(ms, Policy{Reach: pol})
		if !r.Allows("cos-tong", "dev") {
			t.Errorf("%s: managed Chief must reach staff of managed dept", pol)
		}
		if !r.Allows("dev", "cos-tong") {
			t.Errorf("%s: staff must reach the Chief in charge of its dept", pol)
		}
		if r.Allows("cos-tong", "cskh") {
			t.Errorf("%s: unmanaged dept must stay walled", pol)
		}
	}
}

func TestOpenAndClosed(t *testing.T) {
	open := NewResolver(duongSinh(), Policy{Reach: ReachOpen})
	if !open.Allows("dev", "cskh") {
		t.Error("open: any department member reaches any other")
	}
	if open.Allows("dev", "assistant") || open.Allows("assistant", "dev") {
		t.Error("open must still be default-deny for agents without a department")
	}
	closed := NewResolver(duongSinh(), Policy{Reach: ReachClosed})
	if !closed.Allows("dev", "qa") {
		t.Error("closed: same department allowed")
	}
	if ok, wall := closed.Check("cos-cn", "cos-mkt"); ok || wall != WallClosed {
		t.Errorf("closed: Chief<->Chief across departments = (%v,%q)", ok, wall)
	}
}

func TestNoChiefDepartmentSpeaksThroughEveryone(t *testing.T) {
	ms := []Member{
		{ID: "a1", Department: "A"}, {ID: "a2", Department: "A"},
		{ID: "b1", Department: "B"},
	}
	r := NewResolver(ms, Policy{Reach: ReachChiefs})
	if ok, wall := r.Check("a1", "b1"); ok || wall != WallNoChief {
		t.Errorf("no Chief anywhere = (%v,%q), want no-chief", ok, wall)
	}
	ms = append(ms, Member{ID: "cb", Department: "B", IsChief: true})
	r = NewResolver(ms, Policy{Reach: ReachChiefs})
	if ok, wall := r.Check("a1", "b1"); ok || wall != WallThroughTheirChief {
		t.Errorf("a1->b1 with Chief in B = (%v,%q)", ok, wall)
	}
	if !r.Allows("a1", "cb") {
		t.Error("staff of a Chief-less dept speaks for it and may reach the other Chief")
	}
}

func TestBlockedPairsAreOneWayAndBeatChiefs(t *testing.T) {
	r := NewResolver(duongSinh(), Policy{
		Reach:   ReachChiefs,
		Blocked: [][2]string{{"Công nghệ", "Marketing"}, {" Đào tạo ", "Đào tạo"}},
	})
	if r.Allows("cos-cn", "cos-mkt") {
		t.Error("blocked pair must stop even Chiefs")
	}
	if !r.Allows("cos-mkt", "cos-cn") {
		t.Error("block is one-way")
	}
	if !r.Allows("data", "tai-lieu") {
		t.Error("same-department pairs are never blocked")
	}
}

func TestHandoffHints(t *testing.T) {
	r := NewResolver(duongSinh(), Policy{Reach: ReachChiefs})
	h := r.Handoff("dev", "cskh")
	if len(h) != 1 || h[0].ID != "cos-cn" {
		t.Errorf("dev->cskh handoff = %v, want [cos-cn]", h)
	}
	h = r.Handoff("cos-cn", "cskh")
	if len(h) != 1 || h[0].ID != "cos-vh" {
		t.Errorf("cos-cn->cskh handoff = %v, want [cos-vh]", h)
	}
	if h := r.Handoff("dev", "assistant"); len(h) != 0 {
		t.Errorf("no handoff for no-department target, got %v", h)
	}
}

func TestInvalidPolicyFallsBackToChiefs(t *testing.T) {
	r := NewResolver(duongSinh(), Policy{Reach: "bogus"})
	if r.Policy().Reach != DefaultReach {
		t.Errorf("reach = %q", r.Policy().Reach)
	}
}

func TestDepartmentsDistinct(t *testing.T) {
	ms := duongSinh()
	ms[0].Managed = []string{"Công nghệ", "Khác"}
	if n := len(NewResolver(ms, Policy{}).Departments()); n != 7 {
		t.Errorf("departments = %d, want 7", n)
	}
}

func TestAssignmentRoundTrip(t *testing.T) {
	base := json.RawMessage(`{"allow_image_generation":false,"x":1}`)
	merged, err := MergeAssignment(base, Assignment{Department: " Công nghệ ", IsChief: true, Managed: []string{"MKT", "MKT", " "}})
	if err != nil {
		t.Fatal(err)
	}
	a := ParseAssignment(merged)
	if a.Department != "Công nghệ" || !a.IsChief || len(a.Managed) != 1 || a.Managed[0] != "MKT" {
		t.Fatalf("parsed = %+v", a)
	}
	var bag map[string]any
	_ = json.Unmarshal(merged, &bag)
	if bag["x"] != float64(1) || bag["allow_image_generation"] != false {
		t.Errorf("unrelated keys lost: %s", merged)
	}
	cleared, _ := MergeAssignment(merged, Assignment{})
	if got := ParseAssignment(cleared); got.Department != "" || got.IsChief || len(got.Managed) != 0 {
		t.Errorf("cleared = %+v", got)
	}
	bag = map[string]any{}
	_ = json.Unmarshal(cleared, &bag)
	if _, has := bag[KeyDepartment]; has {
		t.Errorf("department key should be removed: %s", cleared)
	}
	if got := ParseAssignment(nil); got.Department != "" {
		t.Error("nil config")
	}
	if got := ParseAssignment(json.RawMessage(`not json`)); got.Department != "" {
		t.Error("bad json")
	}
	nonChief, _ := MergeAssignment(nil, Assignment{Department: "X", Managed: []string{"Y"}})
	if got := ParseAssignment(nonChief); len(got.Managed) != 0 {
		t.Errorf("non-Chief must not keep managed: %+v", got)
	}
}

func TestParseBlocked(t *testing.T) {
	if got := ParseBlocked(`[["A","B"]]`); len(got) != 1 || got[0] != [2]string{"A", "B"} {
		t.Errorf("got %v", got)
	}
	if ParseBlocked("") != nil || ParseBlocked("x") != nil {
		t.Error("bad input must yield nil")
	}
}

func TestUntargetableMembersNeverReceiveDerivedHandoffs(t *testing.T) {
	ms := duongSinh()
	for i := range ms {
		if ms[i].ID == "qa" {
			ms[i].Untargetable = true
		}
	}
	r := NewResolver(ms, Policy{Reach: ReachChiefs})
	if ok, wall := r.Check("dev", "qa"); ok || wall != WallNotTargetable {
		t.Errorf("dev->qa = (%v,%q), want not-targetable", ok, wall)
	}
	if !r.Allows("qa", "dev") {
		t.Error("an untargetable member may still hand work out")
	}
	// qa had 5 inbound edges: 4 department peers + its COS.
	if got := len(r.Edges()); got != 90-5 {
		t.Errorf("edges = %d, want %d", got, 90-5)
	}
}

func TestPreserveAssignmentOnGenericUpdate(t *testing.T) {
	old := json.RawMessage(`{"department":"CN","is_chief":true,"managed_departments":["MKT"],"x":1}`)
	got := PreserveRaw(old, json.RawMessage(`{"y":2}`))
	a := ParseAssignment(got)
	if a.Department != "CN" || !a.IsChief || len(a.Managed) != 1 {
		t.Errorf("assignment lost: %s", got)
	}
	// An update that sets department keys itself wins.
	got = PreserveRaw(old, json.RawMessage(`{"department":"Other"}`))
	if a := ParseAssignment(got); a.Department != "Other" || a.IsChief {
		t.Errorf("explicit keys must win: %s", got)
	}
	// Nothing to preserve / bad input stays untouched.
	if string(PreserveRaw(nil, json.RawMessage(`{"y":2}`))) != `{"y":2}` {
		t.Error("no old config: unchanged")
	}
	if string(PreserveRaw(old, json.RawMessage(`nope`))) != `nope` {
		t.Error("bad incoming: unchanged")
	}
}
