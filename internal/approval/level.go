// Package approval implements per-agent tool approval (GĐ4b): an agent's approval level decides
// which tool effect classes need a human decision, requests are persisted so a run can be paused
// and continued across restarts, and only authenticated approvers can decide.
package approval

import (
	"context"
	"encoding/json"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Level is how much an agent may do without asking. Order: Ask < Edits < Full.
type Level string

const (
	// LevelAsk asks before every write, dispatch, outward and exec call.
	LevelAsk Level = "ask"
	// LevelEdits lets local writes and dispatches through; asks for outward and exec.
	LevelEdits Level = "edits"
	// LevelFull never asks (today's behaviour, and the default).
	LevelFull Level = "full"
)

func (l Level) rank() int {
	switch l {
	case LevelAsk:
		return 0
	case LevelEdits:
		return 1
	default:
		return 2
	}
}

// Normalize maps empty/unknown values to LevelFull so a typo never locks an agent out.
func Normalize(l Level) Level {
	switch l {
	case LevelAsk, LevelEdits:
		return l
	default:
		return LevelFull
	}
}

// Min returns the stricter of two levels (a delegated/sub run never exceeds its parent).
func Min(a, b Level) Level {
	a, b = Normalize(a), Normalize(b)
	if a.rank() <= b.rank() {
		return a
	}
	return b
}

// Needs reports whether a tool of class c needs approval at level l.
func Needs(l Level, c tools.EffectClass) bool {
	switch Normalize(l) {
	case LevelAsk:
		return c != tools.EffectRead
	case LevelEdits:
		return c == tools.EffectOutward || c == tools.EffectExec
	default:
		return false
	}
}

type levelKey struct{}
type unattendedKey struct{}

// WithLevel sets the effective approval level of the current run.
func WithLevel(ctx context.Context, l Level) context.Context {
	return context.WithValue(ctx, levelKey{}, Normalize(l))
}

// LevelFromContext returns the run's level, LevelFull when none was set.
func LevelFromContext(ctx context.Context) Level {
	if l, ok := ctx.Value(levelKey{}).(Level); ok {
		return l
	}
	return LevelFull
}

// Inherit returns ctx with the level min(parent level in ctx, own): used when a run starts so a
// delegated or subagent run can never be less strict than the run that spawned it.
func Inherit(ctx context.Context, own Level) context.Context {
	return WithLevel(ctx, Min(LevelFromContext(ctx), own))
}

// WithUnattended marks a run nobody is watching (cron, heartbeat, webhook): approval requests are
// saved and the run stops instead of waiting for a person.
func WithUnattended(ctx context.Context) context.Context {
	return context.WithValue(ctx, unattendedKey{}, true)
}

// Unattended reports whether the run was marked with WithUnattended.
func Unattended(ctx context.Context) bool {
	v, _ := ctx.Value(unattendedKey{}).(bool)
	return v
}

// Policy is an agent's approval configuration, stored in agents.other_config under "approval".
type Policy struct {
	Level     Level    `json:"level,omitempty"`     // ask | edits | full (default full)
	Approvers []string `json:"approvers,omitempty"` // user IDs besides tenant admins who may decide
}

// PolicyFromOtherConfig reads the policy from an agent's other_config JSON. Missing or malformed
// config yields the default (full, no extra approvers): a typo never locks an agent out.
func PolicyFromOtherConfig(raw []byte) Policy {
	if len(raw) <= 2 {
		return Policy{Level: LevelFull}
	}
	var bag struct {
		Approval Policy `json:"approval"`
	}
	if json.Unmarshal(raw, &bag) != nil {
		return Policy{Level: LevelFull}
	}
	p := bag.Approval
	p.Level = Normalize(p.Level)
	return p
}

type resumeAgentKey struct{}

// WithResumeAgent pins the agent a resumed run must use. The session key cannot be trusted to
// name it (webhook/delegate/ephemeral sessions use other shapes), and running the wrong agent would
// expose another agent's history and never match the grant.
func WithResumeAgent(ctx context.Context, agentID string) context.Context {
	return context.WithValue(ctx, resumeAgentKey{}, agentID)
}

// ResumeAgentFromContext returns the pinned agent ID, or "".
func ResumeAgentFromContext(ctx context.Context) string {
	v, _ := ctx.Value(resumeAgentKey{}).(string)
	return v
}
