package cron

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"time"
)

const (
	DefaultMaxRunDuration = 3 * time.Hour
	DefaultMaxDailyRuns   = 24
	DefaultMaxCatchupAge  = 12 * time.Hour
	StaggerStep           = 15 * time.Second
	MaxStaggerSlots       = 40
)

// IsQuietOutput reports whether an agent's output is a structured {"quiet": true} signal
// indicating nothing should be delivered to channels.
func IsQuietOutput(content string) bool {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return false
	}
	var obj struct {
		Quiet bool `json:"quiet"`
	}
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return false
	}
	return obj.Quiet
}

// BackoffDelay computes exponential backoff for consecutive cron job errors:
// 15m * 2^(errors-1), capped at 4h, with +/-15% jitter.
func BackoffDelay(consecutiveErrors int) time.Duration {
	if consecutiveErrors <= 0 {
		return 0
	}
	base := 15 * time.Minute
	maxDelay := 4 * time.Hour
	shift := consecutiveErrors - 1
	if shift > 6 {
		shift = 6
	}
	delay := base << shift
	if delay > maxDelay {
		delay = maxDelay
	}
	// Apply +/- 15% jitter.
	jitterRange := float64(delay) * 0.15
	jitter := (rand.Float64()*2 - 1) * jitterRange
	return delay + time.Duration(jitter)
}

// MissedCatchup summarizes missed ticks between prevNextRun and now.
type MissedCatchup struct {
	CatchupAt   *time.Time
	MissedCount int
}

// ComputeMissedCatchup walks ticks from prevNextRun up to now using nextFn.
// If the latest missed tick is within maxCatchupAge, it is returned in CatchupAt and older
// ticks are counted in MissedCount. Otherwise all missed ticks are counted in MissedCount.
func ComputeMissedCatchup(prevNextRun, now time.Time, maxCatchupAge time.Duration, nextFn func(after time.Time) *time.Time) MissedCatchup {
	if prevNextRun.IsZero() || prevNextRun.After(now) {
		return MissedCatchup{}
	}
	if maxCatchupAge <= 0 {
		maxCatchupAge = DefaultMaxCatchupAge
	}
	var ticks []time.Time
	cur := prevNextRun
	const maxWalk = 1000
	for len(ticks) < maxWalk && cur.Before(now) {
		ticks = append(ticks, cur)
		nxt := nextFn(cur)
		if nxt == nil || !nxt.After(cur) {
			break
		}
		cur = *nxt
	}
	if len(ticks) == 0 {
		return MissedCatchup{}
	}
	latest := ticks[len(ticks)-1]
	if now.Sub(latest) <= maxCatchupAge {
		return MissedCatchup{
			CatchupAt:   &latest,
			MissedCount: len(ticks) - 1,
		}
	}
	return MissedCatchup{
		MissedCount: len(ticks),
	}
}

// StaggerOffset returns a bounded startup stagger duration for slot index idx.
func StaggerOffset(idx int) time.Duration {
	if idx <= 0 {
		return 0
	}
	slot := idx % MaxStaggerSlots
	return time.Duration(slot) * StaggerStep
}
