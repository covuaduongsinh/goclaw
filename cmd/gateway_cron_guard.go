package cmd

import (
	"log/slog"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/runguard"
)

// cronAttemptError decides whether a failed cron attempt may be retried. When the attempt already
// executed an outward tool (message, email, webhook, …) it wraps err with runguard.ErrInterrupted
// so cron.ExecuteWithRetry stops: the job is recorded as an error, never re-run.
func cronAttemptError(guard *runguard.Tracker, jobName string, err error) error {
	out := runguard.AttemptError(guard, "cron job "+jobName, err)
	if out != err {
		slog.Warn("security.run_not_replayed", "source", "cron", "job", jobName,
			"outward_tools", guard.OutwardTools(), "error", err)
	}
	return out
}

// cronTimeoutGrace is how long a timed-out cron attempt waits for its (already cancelled) run to
// wind down before the replay guard is consulted.
const cronTimeoutGrace = 3 * time.Second
