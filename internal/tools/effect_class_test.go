package tools

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/runguard"
)

// builtinToolNames statically discovers every built-in tool: a type that has Name() returning a
// string literal together with Parameters() and Execute() methods, in the packages that define
// tools. This keeps the registry-coverage check independent of runtime wiring/feature flags.
func builtinToolNames(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, dir := range []string{".", "../mcp", "../../pkg/browser"} {
		fset := token.NewFileSet()
		pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", dir, err)
		}
		for _, pkg := range pkgs {
			nameOf := map[string]string{}
			hasExec, hasParams := map[string]bool{}, map[string]bool{}
			for _, f := range pkg.Files {
				for _, d := range f.Decls {
					fd, ok := d.(*ast.FuncDecl)
					if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
						continue
					}
					recv := recvTypeName(fd.Recv.List[0].Type)
					switch fd.Name.Name {
					case "Execute":
						hasExec[recv] = true
					case "Parameters":
						hasParams[recv] = true
					case "Name":
						if fd.Body == nil || len(fd.Body.List) != 1 {
							continue
						}
						if rs, ok := fd.Body.List[0].(*ast.ReturnStmt); ok && len(rs.Results) == 1 {
							if bl, ok := rs.Results[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
								v, _ := strconv.Unquote(bl.Value)
								nameOf[recv] = v
							}
						}
					}
				}
			}
			for recv, n := range nameOf {
				if hasExec[recv] && hasParams[recv] {
					names = append(names, n)
				}
			}
		}
	}
	sort.Strings(names)
	return names
}

func recvTypeName(e ast.Expr) string {
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func TestEveryBuiltinToolHasDeclaredEffectClass(t *testing.T) {
	names := builtinToolNames(t)
	if len(names) < 30 {
		t.Fatalf("discovery found only %d tools (%v); the scan is broken", len(names), names)
	}
	valid := map[EffectClass]bool{EffectRead: true, EffectWriteLocal: true, EffectOutward: true, EffectExec: true, EffectDispatch: true}
	for _, n := range names {
		c, ok := builtinEffectClass[n]
		if !ok {
			t.Errorf("built-in tool %q has no entry in builtinEffectClass (add its EffectClass)", n)
			continue
		}
		if !valid[c] {
			t.Errorf("tool %q has invalid class %q", n, c)
		}
	}
	// Entries must refer to real tools (no stale names).
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	for _, n := range BuiltinEffectClassNames() {
		if !known[n] {
			t.Errorf("builtinEffectClass has %q but no such built-in tool was found", n)
		}
	}
}

type declaredTool struct{ *mockTool }

func (declaredTool) EffectClass() EffectClass { return EffectRead }

func TestClassifyTool(t *testing.T) {
	if got := ClassifyToolName("message"); got != EffectOutward {
		t.Fatalf("message = %q", got)
	}
	if got := ClassifyToolName("read_file"); got != EffectRead {
		t.Fatalf("read_file = %q", got)
	}
	if got := ClassifyToolName("mcp_unknown__do_thing"); got != EffectOutward {
		t.Fatalf("unknown must default to outward, got %q", got)
	}
	if got := ClassifyTool(declaredTool{&mockTool{name: "mcp_x__get"}}); got != EffectRead {
		t.Fatalf("self-declared class must win, got %q", got)
	}
	if !EffectOutward.ReplayUnsafe() || EffectExec.ReplayUnsafe() || EffectRead.ReplayUnsafe() || EffectWriteLocal.ReplayUnsafe() {
		t.Fatal("only outward is replay-unsafe")
	}
	r := NewRegistry()
	r.Register(declaredTool{&mockTool{name: "mcp_x__get"}})
	if got := r.EffectClassOf("mcp_x__get"); got != EffectRead {
		t.Fatalf("registry class = %q", got)
	}
	if got := r.EffectClassOf("nope"); got != EffectOutward {
		t.Fatalf("unregistered = %q", got)
	}
}

func TestRegistryMarksOutwardForReplayGuard(t *testing.T) {
	r := NewRegistry()
	r.Register(&mockTool{name: "message"})
	r.Register(&mockTool{name: "read_file"})
	tr := runguard.NewTracker()
	ctx := runguard.WithTracker(context.Background(), tr)

	r.Execute(ctx, "read_file", map[string]any{"a": 1})
	if tr.OutwardPerformed() {
		t.Fatal("read tool must not mark the tracker")
	}
	r.Execute(ctx, "message", map[string]any{"a": 1})
	if got := tr.OutwardTools(); len(got) != 1 || got[0] != "message" {
		t.Fatalf("outward tools = %v", got)
	}
	// No tracker in ctx: executing must still work.
	r.Execute(context.Background(), "message", map[string]any{"a": 1})
}

func TestDispatchToolsAreReplayUnsafe(t *testing.T) {
	for _, n := range []string{"spawn", "delegate", "team_tasks", "cron", "heartbeat"} {
		if !ClassifyToolName(n).ReplayUnsafe() {
			t.Errorf("%s dispatches work that outlives the attempt; must be replay-unsafe", n)
		}
	}
	if ClassifyToolName("write_file").ReplayUnsafe() || ClassifyToolName("exec").ReplayUnsafe() {
		t.Error("write_file/exec must stay replayable (design: only outward)")
	}
}

type gatedTool struct{ onExec func() }

func (gatedTool) Name() string               { return "message" }
func (gatedTool) Description() string        { return "" }
func (gatedTool) Parameters() map[string]any { return nil }
func (g gatedTool) Execute(context.Context, map[string]any) *Result {
	g.onExec()
	return NewResult("sent")
}

type stubGate struct{ block bool }

func (g stubGate) Gate(context.Context, Tool, EffectClass, map[string]any) *Result {
	if g.block {
		return ErrorResult("blocked by approval")
	}
	return nil
}

func TestRegistryApprovalGateBlocksBeforeExecuteAndBeforeReplayMark(t *testing.T) {
	r := NewRegistry()
	called := false
	r.Register(&gatedTool{onExec: func() { called = true }})
	tracker := runguard.NewTracker()
	ctx := runguard.WithTracker(context.Background(), tracker)

	r.SetApprovalGate(stubGate{block: true})
	res := r.ExecuteWithContext(ctx, "message", map[string]any{"x": 1}, "", "", "", "", nil)
	if !res.IsError || called {
		t.Fatalf("a blocked call must not execute (called=%v, res=%+v)", called, res)
	}
	if tracker.OutwardPerformed() {
		t.Fatal("a call blocked by approval performed nothing; the replay guard must stay clean")
	}

	r.SetApprovalGate(stubGate{block: false})
	r.ExecuteWithContext(ctx, "message", map[string]any{"x": 1}, "", "", "", "", nil)
	if !called || !tracker.OutwardPerformed() {
		t.Fatal("an allowed call executes and marks the replay guard")
	}
	if r.Clone().approvalGate == nil {
		t.Fatal("Clone must keep the approval gate")
	}
}
