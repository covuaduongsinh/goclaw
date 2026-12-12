package cmd

import "testing"

func TestApprovalsCmdStructure(t *testing.T) {
	c := approvalsCmd()
	if c.Use != "approvals" {
		t.Fatalf("Use = %q, want approvals", c.Use)
	}
	want := map[string]bool{"list": false, "approve": false, "deny": false}
	for _, sub := range c.Commands() {
		if _, ok := want[sub.Name()]; ok {
			want[sub.Name()] = true
		}
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("missing subcommand %q", name)
		}
	}
}
