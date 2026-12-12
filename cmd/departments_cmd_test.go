package cmd

import "testing"

func TestDepartmentsFileToParams(t *testing.T) {
	var f departmentsFile
	f.Departments = append(f.Departments, struct {
		Name    string   `json:"name"`
		Chiefs  []string `json:"chiefs"`
		Managed []string `json:"managed,omitempty"`
		Members []string `json:"members"`
	}{Name: " CN ", Chiefs: []string{"cos-cn"}, Managed: []string{"MKT"}, Members: []string{"dev", "qa"}})
	p, err := departmentsFileToParams(f, true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Replace || len(p.Assignments) != 3 {
		t.Fatalf("params = %+v", p)
	}
	if a := p.Assignments[0]; a.Agent != "cos-cn" || !a.IsChief || a.Department != "CN" || len(a.ManagedDepartments) != 1 {
		t.Errorf("chief = %+v", a)
	}
	if a := p.Assignments[1]; a.IsChief || len(a.ManagedDepartments) != 0 {
		t.Errorf("member must not inherit Chief/managed: %+v", a)
	}
}

func TestDepartmentsFileRejectsDuplicatesAndBadPolicy(t *testing.T) {
	mk := func(chiefs, members []string) departmentsFile {
		var f departmentsFile
		f.Departments = append(f.Departments, struct {
			Name    string   `json:"name"`
			Chiefs  []string `json:"chiefs"`
			Managed []string `json:"managed,omitempty"`
			Members []string `json:"members"`
		}{Name: "A", Chiefs: chiefs, Members: members})
		return f
	}
	if _, err := departmentsFileToParams(mk([]string{"x"}, []string{"x"}), false); err == nil {
		t.Error("an agent in two roles must be rejected")
	}
	if _, err := departmentsFileToParams(mk(nil, []string{" "}), false); err == nil {
		t.Error("empty agent name must be rejected")
	}
}

func TestSubstituteDepartmentVars(t *testing.T) {
	got, err := substituteDepartmentVars(`{"a":"${X}","b":"${X}"}`, []string{"X=cos"})
	if err != nil || got != `{"a":"cos","b":"cos"}` {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := substituteDepartmentVars(`{"a":"${Y}"}`, nil); err == nil {
		t.Error("unresolved placeholder must fail")
	}
	if _, err := substituteDepartmentVars(`x`, []string{"bad"}); err == nil {
		t.Error("malformed --var must fail")
	}
}
