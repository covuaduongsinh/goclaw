package tools

import (
	"context"

	"github.com/nextlevelbuilder/goclaw/internal/runguard"
)

// EffectClass says what kind of side effect a tool can have. It drives approvals (GĐ4b) and the
// rule that a run which already performed an outward action is never replayed (GĐ4a).
type EffectClass string

const (
	// EffectRead only reads: files in the workspace, memory, search, HTTP GET-style fetches.
	EffectRead EffectClass = "read"
	// EffectWriteLocal changes state owned by this gateway: workspace files, memory, skills,
	// schedules, task boards, media generation into the workspace.
	EffectWriteLocal EffectClass = "write_local"
	// EffectOutward reaches people or systems outside the gateway: channel messages, email,
	// webhooks, credentialed CLIs, browsers, remote sessions, MCP/app calls with side effects.
	EffectOutward EffectClass = "outward"
	// EffectExec runs shell commands in the sandbox/workspace. Known limitation: credentialed CLIs
	// (gh, git push, ...) run through exec and are NOT treated as outward by the replay guard.
	EffectExec EffectClass = "exec"
	// EffectDispatch hands work to something that keeps running after the current attempt ends
	// (subagents, delegated runs, team task dispatch, running a cron job now). Approvals treat it
	// like write_local, but a retry would dispatch the same work twice, so it is replay-unsafe.
	EffectDispatch EffectClass = "dispatch"
)

// EffectClassifier is implemented by tools that declare their own class (e.g. MCP bridge tools,
// whose class depends on admin configuration).
type EffectClassifier interface {
	EffectClass() EffectClass
}

// builtinEffectClass declares the class of every built-in tool explicitly (not inferred from the
// name). A test fails when a built-in tool is added without an entry here.
var builtinEffectClass = map[string]EffectClass{
	// read
	"read_file": EffectRead, "list_files": EffectRead, "read_image": EffectRead,
	"read_audio": EffectRead, "read_video": EffectRead, "read_document": EffectRead,
	"memory_search": EffectRead, "memory_get": EffectRead, "memory_expand": EffectRead,
	"knowledge_graph_search": EffectRead, "vault_read": EffectRead, "vault_search": EffectRead,
	"sessions_list": EffectRead, "session_status": EffectRead, "sessions_history": EffectRead,
	"datetime": EffectRead, "wait": EffectRead, "web_search": EffectRead, "web_fetch": EffectRead,
	"skill_search": EffectRead, "use_skill": EffectRead,
	"list_group_members": EffectRead, "zalo_list_groups": EffectRead, "mcp_tool_search": EffectRead,

	// write_local
	"write_file": EffectWriteLocal, "edit": EffectWriteLocal, "skill_manage": EffectWriteLocal,
	"publish_skill": EffectWriteLocal, "cron": EffectDispatch, "heartbeat": EffectDispatch,
	"team_tasks": EffectDispatch, "spawn": EffectDispatch, "delegate": EffectDispatch,
	"mcp_credential_manager": EffectWriteLocal, "create_image": EffectWriteLocal,
	"create_audio": EffectWriteLocal, "create_video": EffectWriteLocal, "tts": EffectWriteLocal,

	// outward
	"message": EffectOutward, "send_file": EffectOutward, "sessions_send": EffectOutward,
	"create_forum_topic": EffectOutward, "telegram_manager": EffectOutward,
	"browser":       EffectOutward,
	"claude_remote": EffectOutward, "workstation_exec": EffectOutward,

	// exec
	"exec": EffectExec,
}

// ClassifyTool returns the effect class of t: its own declaration, else the built-in table, else
// "outward" — an unknown tool is assumed to have external side effects.
func ClassifyTool(t Tool) EffectClass {
	if c, ok := t.(EffectClassifier); ok {
		if v := c.EffectClass(); v != "" {
			return v
		}
	}
	return ClassifyToolName(t.Name())
}

// ClassifyToolName classifies by registered name (built-ins only; anything else is outward).
func ClassifyToolName(name string) EffectClass {
	if c, ok := builtinEffectClass[name]; ok {
		return c
	}
	return EffectOutward
}

// BuiltinEffectClassNames lists the built-in tool names with a declared class (for tests/tools).
func BuiltinEffectClassNames() []string {
	out := make([]string, 0, len(builtinEffectClass))
	for n := range builtinEffectClass {
		out = append(out, n)
	}
	return out
}

// ReplayUnsafe reports whether a run that executed a tool of this class must never be re-run.
func (c EffectClass) ReplayUnsafe() bool { return c == EffectOutward || c == EffectDispatch }

// MarkIfReplayUnsafe records on the run guard in ctx (if any) that t is about to execute and its
// class forbids replaying the run. Every path that executes a tool must call this first.
func MarkIfReplayUnsafe(ctx context.Context, t Tool) {
	if g := runguard.FromContext(ctx); g != nil && ClassifyTool(t).ReplayUnsafe() {
		g.MarkOutward(t.Name())
	}
}

// EffectClassOf classifies the tool registered under name (aliases resolved). Unknown names are
// outward, the safe default.
func (r *Registry) EffectClassOf(name string) EffectClass {
	if t, ok := r.Get(name); ok {
		return ClassifyTool(t)
	}
	return ClassifyToolName(name)
}
