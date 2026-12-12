// Package departments derives agent-to-agent delegation reach from a lightweight
// "department + Chief" model, instead of one agent_links row per directed pair.
//
// The semantics are ported from OpenMausBot (shared/department-reach.ts):
//   - every agent has an optional department name and a Chief flag;
//   - a Chief is "in charge" of its own department and of any department listed in
//     its managed_departments;
//   - one tenant-wide policy decides how departments talk to each other:
//     open | chiefs | closed.
//
// GoClaw difference: default-deny. An agent without a department never gets a
// derived edge (explicit agent_links still apply). MausBot treats such bots as open.
package departments

import (
	"sort"
	"strings"
)

// Reach is the tenant-wide cross-department coordination policy.
type Reach string

const (
	// ReachOpen lets every agent that has a department reach every other one.
	ReachOpen Reach = "open"
	// ReachChiefs sends cross-department work through Chiefs only.
	ReachChiefs Reach = "chiefs"
	// ReachClosed keeps work inside a department (a Chief still reaches into the
	// departments it is in charge of).
	ReachClosed Reach = "closed"
)

// DefaultReach is used when no policy has been stored.
const DefaultReach = ReachChiefs

// Valid reports whether r is a known policy value.
func (r Reach) Valid() bool {
	switch r {
	case ReachOpen, ReachChiefs, ReachClosed:
		return true
	}
	return false
}

// Wall says why the department rule stops one agent handing work to another.
type Wall string

const (
	WallNone              Wall = ""
	WallNoDepartment      Wall = "no-department"
	WallNotTargetable     Wall = "not-targetable"
	WallBlocked           Wall = "blocked"
	WallClosed            Wall = "closed"
	WallThroughOwnChief   Wall = "through-own-chief"
	WallThroughTheirChief Wall = "through-their-chief"
	WallNoChief           Wall = "no-chief"
)

// Policy is the tenant policy.
type Policy struct {
	Reach Reach
	// Blocked lists one-way department pairs: an agent in [0] never hands work to
	// an agent in [1], Chiefs included.
	Blocked [][2]string
}

// Member is the department-relevant view of one agent.
type Member struct {
	ID         string // agent UUID as string (opaque to this package)
	Key        string // agent_key (for messages)
	Department string
	IsChief    bool
	Managed    []string // extra departments this Chief is in charge of
	// Untargetable members may hand work out but never receive derived hand-offs
	// (open agents: explicit links to them are rejected for the same reason).
	Untargetable bool
}

// Edge is one derived "From may delegate to To" relation.
type Edge struct {
	From string // Member.ID
	To   string // Member.ID
}

// Resolver evaluates reach for a fixed set of members and a policy. It is
// immutable after construction and safe for concurrent use.
type Resolver struct {
	policy  Policy
	members []Member
	byID    map[string]*Member
	// chiefCount[dept] = number of Chiefs in charge of dept (own or managed).
	chiefCount map[string]int
	blocked    map[[2]string]struct{}
}

// NewResolver builds a Resolver. Department names are trimmed; an unknown or empty
// policy reach falls back to DefaultReach.
func NewResolver(members []Member, policy Policy) *Resolver {
	if !policy.Reach.Valid() {
		policy.Reach = DefaultReach
	}
	r := &Resolver{
		policy:     policy,
		members:    make([]Member, len(members)),
		byID:       make(map[string]*Member, len(members)),
		chiefCount: make(map[string]int),
		blocked:    make(map[[2]string]struct{}, len(policy.Blocked)),
	}
	for i, m := range members {
		m.Department = strings.TrimSpace(m.Department)
		m.Managed = cleanNames(m.Managed)
		r.members[i] = m
	}
	for i := range r.members {
		m := &r.members[i]
		r.byID[m.ID] = m
		for _, d := range r.chargeOf(m) {
			r.chiefCount[d]++
		}
	}
	for _, p := range policy.Blocked {
		a, b := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		if a != "" && b != "" && a != b {
			r.blocked[[2]string{a, b}] = struct{}{}
		}
	}
	return r
}

// Policy returns the effective policy.
func (r *Resolver) Policy() Policy { return r.policy }

// Members returns the (normalised) members the resolver was built from.
func (r *Resolver) Members() []Member { return r.members }

// chargeOf lists the departments a Chief is in charge of: its own + managed.
func (r *Resolver) chargeOf(m *Member) []string {
	if !m.IsChief {
		return nil
	}
	out := make([]string, 0, 1+len(m.Managed))
	if m.Department != "" {
		out = append(out, m.Department)
	}
	for _, d := range m.Managed {
		if d != m.Department {
			out = append(out, d)
		}
	}
	return out
}

// inChargeOf reports whether m is a Chief in charge of dept.
func (r *Resolver) inChargeOf(m *Member, dept string) bool {
	if !m.IsChief || dept == "" {
		return false
	}
	if m.Department == dept {
		return true
	}
	for _, d := range m.Managed {
		if d == dept {
			return true
		}
	}
	return false
}

// speaksFor reports whether m speaks for its own department across the wall:
// its Chiefs, or every member while nobody is in charge of it.
func (r *Resolver) speaksFor(m *Member) bool {
	return r.inChargeOf(m, m.Department) || r.chiefCount[m.Department] == 0
}

// Check evaluates whether from may hand work to to under the department rule.
// Unknown IDs and from == to are refused (ok=false, wall=WallNone).
func (r *Resolver) Check(fromID, toID string) (ok bool, wall Wall) {
	from, to := r.byID[fromID], r.byID[toID]
	if from == nil || to == nil || from == to {
		return false, WallNone
	}
	return r.check(from, to)
}

func (r *Resolver) check(from, to *Member) (bool, Wall) {
	mine, theirs := from.Department, to.Department
	if mine == "" || theirs == "" {
		return false, WallNoDepartment
	}
	if to.Untargetable {
		return false, WallNotTargetable
	}
	if mine == theirs {
		return true, WallNone
	}
	if _, bad := r.blocked[[2]string{mine, theirs}]; bad {
		return false, WallBlocked
	}
	if r.policy.Reach == ReachOpen {
		return true, WallNone
	}
	// A Chief in charge of a department reaches into it, and anyone reaches the
	// Chief in charge of their own department, under every rule.
	if r.inChargeOf(from, theirs) || r.inChargeOf(to, mine) {
		return true, WallNone
	}
	if r.policy.Reach == ReachClosed {
		return false, WallClosed
	}
	if !r.speaksFor(from) {
		return false, WallThroughOwnChief
	}
	if !r.speaksFor(to) {
		return false, WallThroughTheirChief
	}
	if r.inChargeOf(from, mine) || r.inChargeOf(to, theirs) {
		return true, WallNone
	}
	return false, WallNoChief
}

// Allows is Check without the reason.
func (r *Resolver) Allows(fromID, toID string) bool {
	ok, _ := r.Check(fromID, toID)
	return ok
}

// Targets returns the members from may hand work to, in stable member order.
func (r *Resolver) Targets(fromID string) []Member {
	from := r.byID[fromID]
	if from == nil || from.Department == "" {
		return nil
	}
	var out []Member
	for i := range r.members {
		to := &r.members[i]
		if to == from {
			continue
		}
		if ok, _ := r.check(from, to); ok {
			out = append(out, *to)
		}
	}
	return out
}

// Sources returns the members that may hand work to toID.
func (r *Resolver) Sources(toID string) []Member {
	to := r.byID[toID]
	if to == nil || to.Department == "" {
		return nil
	}
	var out []Member
	for i := range r.members {
		from := &r.members[i]
		if from == to {
			continue
		}
		if ok, _ := r.check(from, to); ok {
			out = append(out, *from)
		}
	}
	return out
}

// Edges returns every derived edge, sorted by (From, To) member order.
func (r *Resolver) Edges() []Edge {
	var out []Edge
	for i := range r.members {
		from := &r.members[i]
		if from.Department == "" {
			continue
		}
		for j := range r.members {
			if i == j {
				continue
			}
			if ok, _ := r.check(from, &r.members[j]); ok {
				out = append(out, Edge{From: from.ID, To: r.members[j].ID})
			}
		}
	}
	return out
}

// Chiefs returns the Chiefs in charge of dept, its own first (stable otherwise).
func (r *Resolver) Chiefs(dept string) []Member {
	dept = strings.TrimSpace(dept)
	var out []Member
	for i := range r.members {
		if r.inChargeOf(&r.members[i], dept) {
			out = append(out, r.members[i])
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		return out[a].Department == dept && out[b].Department != dept
	})
	return out
}

// Handoff suggests whom from should give the work to when the wall stops a direct
// hand-off to to: its own Chief(s) for through-own-chief, the target department's
// Chief(s) for through-their-chief. Empty when no better route exists.
func (r *Resolver) Handoff(fromID, toID string) []Member {
	from, to := r.byID[fromID], r.byID[toID]
	if from == nil || to == nil {
		return nil
	}
	_, wall := r.check(from, to)
	var cands []Member
	switch wall {
	case WallThroughOwnChief:
		cands = r.Chiefs(from.Department)
	case WallThroughTheirChief:
		cands = r.Chiefs(to.Department)
	case WallNoChief, WallClosed:
		cands = r.Chiefs(to.Department)
	}
	out := cands[:0:0]
	for _, c := range cands {
		if c.ID != from.ID && r.Allows(from.ID, c.ID) {
			out = append(out, c)
		}
	}
	return out
}

// Departments returns the distinct department names (own + managed), sorted.
func (r *Resolver) Departments() []string {
	set := map[string]struct{}{}
	for _, m := range r.members {
		if m.Department != "" {
			set[m.Department] = struct{}{}
		}
		for _, d := range m.Managed {
			set[d] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func cleanNames(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
