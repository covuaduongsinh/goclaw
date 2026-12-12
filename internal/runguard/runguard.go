// Package runguard records whether an agent run attempt already performed an outward action
// (a message, email, webhook or other call that reaches beyond the gateway) so that retry /
// redelivery / resume paths never run the same logical request a second time and repeat it.
//
// The caller of an attempt puts a Tracker in the context; the tool registry marks it right before
// executing a tool whose effect class is outward. After a failure the caller asks the tracker
// whether replaying is safe.
package runguard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ErrInterrupted marks a run that failed after performing an outward action. It is returned
// instead of retrying; callers surface it to the user as "interrupted" (never re-run).
var ErrInterrupted = errors.New("run interrupted after an outward action; not replayed")

type ctxKey struct{}

// Tracker accumulates the outward tools one attempt executed. Safe for concurrent use (parallel
// tool calls).
type Tracker struct {
	mu    sync.Mutex
	tools []string
}

// NewTracker returns an empty tracker.
func NewTracker() *Tracker { return &Tracker{} }

// WithTracker returns ctx carrying t.
func WithTracker(ctx context.Context, t *Tracker) context.Context {
	return context.WithValue(ctx, ctxKey{}, t)
}

// FromContext returns the tracker in ctx, or nil.
func FromContext(ctx context.Context) *Tracker {
	t, _ := ctx.Value(ctxKey{}).(*Tracker)
	return t
}

// MarkOutward records that tool (an outward-class tool) is about to execute.
func (t *Tracker) MarkOutward(tool string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.tools = append(t.tools, tool)
	t.mu.Unlock()
}

// OutwardPerformed reports whether any outward tool has started in this attempt.
func (t *Tracker) OutwardPerformed() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.tools) > 0
}

// OutwardTools returns the outward tool names executed so far, in order.
func (t *Tracker) OutwardTools() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.tools...)
}

// SafeToReplay is the single decision every retry path must use: a failed attempt may be re-run
// only if it performed no outward action.
func SafeToReplay(t *Tracker) bool { return !t.OutwardPerformed() }

// AttemptError decides what a retry loop does with a failed attempt. It returns err unchanged
// when replaying is safe (or err is nil). When the attempt already performed an outward action it
// returns err wrapped with ErrInterrupted (listing the tools), which retry loops must treat as
// terminal. source labels the path ("cron", "heartbeat", ...) in the message.
func AttemptError(t *Tracker, source string, err error) error {
	if err == nil || SafeToReplay(t) {
		return err
	}
	return fmt.Errorf("%w (%s, after outward tools: %s): %w", ErrInterrupted, source, strings.Join(t.OutwardTools(), ","), err)
}
