package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/cron"
	"github.com/nextlevelbuilder/goclaw/internal/cron/precheck"
	"github.com/nextlevelbuilder/goclaw/internal/safego"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func (s *PGCronStore) GetDueJobs(now time.Time) []store.CronJob {
	s.mu.Lock()
	if !s.cacheLoaded || time.Since(s.cacheTime) > s.cacheTTL {
		s.refreshJobCache()
	}
	jobs := s.jobCache
	s.mu.Unlock()

	var due []store.CronJob
	for i := range jobs {
		if jobs[i].Enabled && jobs[i].State.NextRunAtMS != nil {
			nextRun := time.UnixMilli(*jobs[i].State.NextRunAtMS)
			if !nextRun.After(now) {
				due = append(due, jobs[i])
			}
		}
	}
	return due
}

// refreshJobCache reloads all enabled jobs from DB. Must be called with mu held.
func (s *PGCronStore) refreshJobCache() {
	rows, err := s.db.QueryContext(s.baseCtx,
		`SELECT id, tenant_id, agent_id, user_id, name, enabled, schedule_kind, cron_expression, run_at, timezone,
		 interval_ms, payload, delete_after_run, stateless, deliver, deliver_channel, deliver_to, wake_heartbeat,
		 next_run_at, last_run_at, last_status, last_error,
		 created_at, updated_at, provider_id, model,
		 max_run_duration_seconds, max_daily_runs, consecutive_errors, precheck_config, precheck_cursor FROM cron_jobs WHERE enabled = true`)
	if err != nil {
		return
	}
	defer rows.Close()

	s.jobCache = nil
	for rows.Next() {
		job, err := scanCronRow(rows)
		if err != nil {
			continue
		}
		s.jobCache = append(s.jobCache, *job)
	}
	s.cacheLoaded = true
	s.cacheTime = time.Now()
}

// InvalidateCache forces a cache refresh on the next GetDueJobs call.
func (s *PGCronStore) InvalidateCache() {
	s.mu.Lock()
	s.cacheLoaded = false
	s.mu.Unlock()
}

// recomputeStaleJobs fixes enabled jobs on startup:
//   - Resets any jobs stuck in 'running' state from a previous crash.
//   - Recomputes next_run_at for jobs where it is NULL (crashed mid-execution).
//   - Advances past-due jobs (next_run_at < now) to their next future run time,
//     preventing a flood of all missed jobs firing simultaneously after downtime.
func (s *PGCronStore) recomputeStaleJobs() {
	// Reset stale 'running' status — jobs that were mid-execution when the server
	// crashed will never self-recover, so mark them as interrupted on startup.
	if res, err := s.db.ExecContext(s.baseCtx,
		`UPDATE cron_jobs SET last_status = 'interrupted' WHERE last_status = 'running'`); err != nil {
		slog.Warn("cron: failed to reset stale running jobs on startup", "error", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("cron: reset stale running jobs to interrupted", "count", n)
	}

	// Fix jobs with NULL next_run_at OR past-due next_run_at.
	// Past-due jobs happen when the server was down and their scheduled time passed.
	// Without this, ALL past-due jobs would fire simultaneously on the first tick.
	// NOTE: After prolonged downtime, all past-due "every" jobs with the same interval
	// will synchronize (all get next_run_at = now + interval). This is inherent because
	// the original schedule anchor is not persisted. After the first execution cycle,
	// anchor-based scheduling in executeOneJob preserves spacing going forward.
	now := time.Now()
	rows, err := s.db.QueryContext(s.baseCtx,
		`SELECT id, tenant_id, schedule_kind, cron_expression, run_at, timezone, interval_ms, next_run_at
		 FROM cron_jobs WHERE enabled = true AND (next_run_at IS NULL OR next_run_at < $1)`, now)
	if err != nil {
		slog.Warn("cron: failed to query stale jobs", "error", err)
		return
	}
	defer rows.Close()

	var fixed int
	for rows.Next() {
		var id, tenantID uuid.UUID
		var scheduleKind string
		var cronExpr, tz *string
		var runAt, prevNextRun *time.Time
		var intervalMS *int64

		if err := rows.Scan(&id, &tenantID, &scheduleKind, &cronExpr, &runAt, &tz, &intervalMS, &prevNextRun); err != nil {
			continue
		}

		schedule := store.CronSchedule{Kind: scheduleKind}
		if cronExpr != nil {
			schedule.Expr = *cronExpr
		}
		if runAt != nil {
			ms := runAt.UnixMilli()
			schedule.AtMS = &ms
		}
		if intervalMS != nil {
			schedule.EveryMS = intervalMS
		}
		if tz != nil {
			schedule.TZ = *tz
		}

		var targetNext *time.Time
		if prevNextRun != nil && prevNextRun.Before(now) {
			catchup := cron.ComputeMissedCatchup(*prevNextRun, now, cron.DefaultMaxCatchupAge, func(after time.Time) *time.Time {
				return computeNextRun(&schedule, after, s.defaultTZ)
			})
			if catchup.MissedCount > 0 {
				_ = s.recordMissedOccurrence(s.baseCtx, tenantID, id, *prevNextRun, catchup.MissedCount)
			}
			if catchup.CatchupAt != nil {
				staggered := now.Add(cron.StaggerOffset(fixed))
				targetNext = &staggered
			}
		}
		if targetNext == nil {
			next := computeNextRun(&schedule, now, s.defaultTZ)
			if next == nil {
				if scheduleKind == "at" {
					if _, err := s.db.ExecContext(s.baseCtx, "UPDATE cron_jobs SET enabled = false, updated_at = $1 WHERE id = $2", now, id); err != nil {
						slog.Warn("cron: failed to disable one-shot job", "id", id, "error", err)
					}
				}
				continue
			}
			staggered := next.Add(cron.StaggerOffset(fixed))
			targetNext = &staggered
		}

		if _, err := s.db.ExecContext(s.baseCtx, "UPDATE cron_jobs SET next_run_at = $1, updated_at = $2 WHERE id = $3", *targetNext, now, id); err != nil {
			slog.Warn("cron: failed to advance stale job", "id", id, "error", err)
		}
		fixed++
	}
	if err := rows.Err(); err != nil {
		slog.Warn("cron: recompute stale iteration error", "error", err)
	}

	if fixed > 0 {
		slog.Info("cron: advanced stale/past-due jobs to next future run", "fixed", fixed)
	}
}

func (s *PGCronStore) runLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.safeCheckAndRunDueJobs()
		}
	}
}

// safeCheckAndRunDueJobs wraps checkAndRunDueJobs with panic recovery
// so a panic in any check/claim logic doesn't kill the runLoop goroutine.
func (s *PGCronStore) safeCheckAndRunDueJobs() {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("cron: checkAndRunDueJobs panicked — runLoop continues", "panic", fmt.Sprint(r))
		}
	}()
	s.checkAndRunDueJobs()
}

func (s *PGCronStore) checkAndRunDueJobs() {
	dueJobs := s.GetDueJobs(time.Now())
	if len(dueJobs) == 0 {
		return
	}

	s.mu.Lock()
	handler := s.onJob
	s.mu.Unlock()

	if handler == nil {
		return
	}

	now := time.Now()
	var claimedJobs []store.CronJob
	for _, job := range dueJobs {
		if id, parseErr := uuid.Parse(job.ID); parseErr == nil && s.claimDueJob(id, now) {
			claimedJobs = append(claimedJobs, job)
		}
	}
	if len(claimedJobs) == 0 {
		return
	}

	// Execute jobs in parallel without blocking the runLoop.
	// Previously wg.Wait() blocked here — if any job hung (e.g. LLM timeout,
	// agent loop stuck), the entire cron scheduler would stop checking for new
	// due jobs. Now each job runs independently; cache is invalidated per-job.
	for _, job := range claimedJobs {
		go func(job store.CronJob) {
			defer safego.Recover(nil, "component", "cron_job", "job_id", job.ID, "job_name", job.Name)
			defer s.InvalidateCache()
			s.executeOneJob(job, handler, true)
		}(job)
	}
}

// executeOneJob runs a single cron job with retry, logs the result, and updates next_run_at.
// executeOneJob runs a claimed job. When reloadClaimed is true (scheduler path),
// it re-reads the job from DB to verify claim invariants (enabled + next_run_at IS NULL).
// When false (manual RunJob path), it uses the already-loaded job directly —
// skipping the reload avoids the enabled=true filter that would reject disabled jobs.
func (s *PGCronStore) executeOneJob(job store.CronJob, handler func(job *store.CronJob) (*store.CronJobResult, error), reloadClaimed bool) {
	// Preserve the original scheduled time before reload clears it.
	// For "every" jobs, this anchor is used to compute the next run from the
	// intended schedule time (not "now"), preventing drift and synchronization
	// of interval-based jobs after server restarts.
	scheduledAtMS := job.State.NextRunAtMS

	// For manual runs (reloadClaimed=false), don't use anchor — manual triggers
	// should reset the schedule to now + interval, not preserve the original offset.
	if !reloadClaimed {
		scheduledAtMS = nil
	}

	var jobUUID uuid.UUID
	if id, parseErr := uuid.Parse(job.ID); parseErr == nil {
		jobUUID = id
		if reloadClaimed {
			freshJob, ok := s.loadClaimedJob(id)
			if !ok {
				slog.Info("cron job skipped after claim state changed", "id", job.ID)
				return
			}
			job = *freshJob
		}
	}

	var occTime *time.Time
	if reloadClaimed && scheduledAtMS != nil && jobUUID != uuid.Nil {
		t := time.UnixMilli(*scheduledAtMS).UTC()
		claimed, err := s.claimOccurrence(s.baseCtx, job.TenantID, jobUUID, t)
		if err != nil {
			slog.Warn("cron: failed to claim occurrence", "job_id", job.ID, "error", err)
		} else if !claimed {
			slog.Info("cron: occurrence already claimed, skipping duplicate", "job_id", job.ID, "scheduled_for", t)
			return
		}
		occTime = &t
	}

	startTime := time.Now()
	var lastResult *store.CronJobResult
	var resultStr string
	var attempts int
	var err error
	var precheckRes precheck.Result
	skippedReason := ""

	// Check daily AI run cap (skip check for deterministic command payloads).
	if jobUUID != uuid.Nil && !job.Payload.IsCommand() {
		maxDaily := job.MaxDailyRuns
		if maxDaily <= 0 {
			maxDaily = cron.DefaultMaxDailyRuns
		}
		if cnt, cerr := s.countRecentAIRuns(s.baseCtx, jobUUID, startTime.Add(-24*time.Hour)); cerr == nil && cnt >= maxDaily {
			skippedReason = "daily_cap"
		}
	}

	// Deterministic precheck before invoking LLM.
	if skippedReason == "" && job.PrecheckConfig != nil && job.PrecheckConfig.Type != "" {
		s.mu.Lock()
		precheckFn := s.onPrecheck
		s.mu.Unlock()
		if precheckFn != nil {
			precheckRes, err = precheckFn(s.baseCtx, &job)
		} else {
			precheckRes, err = precheck.Run(s.baseCtx, *job.PrecheckConfig, job.PrecheckCursor, nil, nil)
		}
		if err == nil && !precheckRes.HasNew {
			skippedReason = "nothing_new"
		}
	}

	if skippedReason != "" {
		if occTime != nil && jobUUID != uuid.Nil {
			_ = s.completeOccurrence(s.baseCtx, jobUUID, *occTime, "skipped", skippedReason)
		}
		s.rescheduleJobAfterRun(jobUUID, job, scheduledAtMS, startTime, "skipped", nil, job.ConsecutiveErrors)
		return
	}

	if err == nil {
		// Wrap handler to fit ExecuteWithRetry's (string, error) signature
		resultStr, attempts, err = cron.ExecuteWithRetry(func() (string, error) {
			r, e := handler(&job)
			if e != nil {
				return "", e
			}
			lastResult = r
			if r != nil {
				return r.Content, nil
			}
			return "", nil
		}, s.retryCfg)
	}

	durationMS := time.Since(startTime).Milliseconds()

	if attempts > 1 {
		slog.Info("cron job retried", "id", job.ID, "attempts", attempts, "success", err == nil)
	}

	now := time.Now()
	status := "ok"
	var lastError *string
	consecErrors := 0
	if err != nil {
		status = "error"
		errStr := err.Error()
		lastError = &errStr
		consecErrors = job.ConsecutiveErrors + 1
	} else if precheckRes.NextCursor != "" && jobUUID != uuid.Nil {
		_ = s.updatePrecheckCursor(s.baseCtx, jobUUID, precheckRes.NextCursor)
	}

	if occTime != nil && jobUUID != uuid.Nil {
		if err != nil {
			reason := ""
			if errors.Is(err, context.DeadlineExceeded) {
				reason = "timeout"
			}
			_ = s.completeOccurrence(s.baseCtx, jobUUID, *occTime, "failed", reason)
		} else if (lastResult != nil && lastResult.Quiet) || cron.IsQuietOutput(resultStr) {
			_ = s.completeOccurrence(s.baseCtx, jobUUID, *occTime, "ran", "quiet")
		} else {
			_ = s.completeOccurrence(s.baseCtx, jobUUID, *occTime, "ran", "")
		}
	}

	// Extract token usage from handler result
	var inputTokens, outputTokens int
	if lastResult != nil {
		inputTokens = lastResult.InputTokens
		outputTokens = lastResult.OutputTokens
	}

	// Log run
	logID := uuid.Must(uuid.NewV7())
	var summary *string
	if err == nil {
		truncated := cron.TruncateOutput(resultStr)
		summary = &truncated
	}
	if jobUUID != uuid.Nil {
		var agentUUID *uuid.UUID
		if aid, aidErr := uuid.Parse(job.AgentID); aidErr == nil {
			agentUUID = &aid
		}
		if _, err := s.db.ExecContext(s.baseCtx,
			`INSERT INTO cron_run_logs (id, job_id, agent_id, status, error, summary, duration_ms, input_tokens, output_tokens, ran_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			logID, jobUUID, agentUUID, status, lastError, summary, durationMS, inputTokens, outputTokens, now,
		); err != nil {
			slog.Warn("cron: failed to insert run log", "job_id", job.ID, "error", err)
		}
	}

	s.rescheduleJobAfterRun(jobUUID, job, scheduledAtMS, now, status, lastError, consecErrors)

	// Emit completion event
	evt := store.CronEvent{Action: "completed", JobID: job.ID, JobName: job.Name, UserID: job.UserID, Status: status}
	if err != nil {
		evt.Action = "error"
		evt.Error = err.Error()
	}
	s.emitEvent(evt)
}

func (s *PGCronStore) rescheduleJobAfterRun(id uuid.UUID, job store.CronJob, scheduledAtMS *int64, now time.Time, status string, lastError *string, consecErrors int) {
	if job.DeleteAfterRun {
		if id != uuid.Nil {
			if _, err := s.db.ExecContext(s.baseCtx, "DELETE FROM cron_jobs WHERE id = $1", id); err != nil {
				slog.Warn("cron: failed to delete one-shot job", "job_id", job.ID, "error", err)
			}
		}
		return
	}
	if id == uuid.Nil {
		return
	}
	schedule := job.Schedule
	var nextRun *time.Time

	if schedule.Kind == "every" && scheduledAtMS != nil && schedule.EveryMS != nil && *schedule.EveryMS > 0 {
		anchor := time.UnixMilli(*scheduledAtMS)
		interval := time.Duration(*schedule.EveryMS) * time.Millisecond
		elapsed := now.Sub(anchor)
		periods := int64(elapsed / interval)
		next := anchor.Add(interval * time.Duration(periods+1))
		nextRun = &next
	} else {
		nextRun = computeNextRun(&schedule, now, s.defaultTZ)
	}

	if consecErrors > 0 && nextRun != nil {
		backoffAt := now.Add(cron.BackoffDelay(consecErrors))
		if nextRun.Before(backoffAt) {
			nextRun = &backoffAt
		}
	}

	var nextRunValue any
	if nextRun != nil {
		nextRunValue = *nextRun
	}
	if _, err := s.db.ExecContext(s.baseCtx,
		`UPDATE cron_jobs SET
		 last_run_at = $1, last_status = $2, last_error = $3, consecutive_errors = $4, updated_at = $5,
		 next_run_at = CASE WHEN enabled = true AND next_run_at IS NULL THEN $6 ELSE next_run_at END
		 WHERE id = $7`,
		now, status, lastError, consecErrors, now, nextRunValue, id,
	); err != nil {
		slog.Warn("cron: failed to update job after run", "job_id", job.ID, "error", err)
	}
}

func (s *PGCronStore) claimDueJob(id uuid.UUID, now time.Time) bool {
	res, err := s.db.ExecContext(
		s.baseCtx,
		`UPDATE cron_jobs
		 SET next_run_at = NULL
		 WHERE id = $1 AND enabled = true AND next_run_at IS NOT NULL AND next_run_at <= $2`,
		id,
		now,
	)
	if err != nil {
		slog.Warn("cron: failed to claim due job", "id", id, "error", err)
		return false
	}

	n, _ := res.RowsAffected()
	return n == 1
}

func (s *PGCronStore) loadClaimedJob(id uuid.UUID) (*store.CronJob, bool) {
	row := s.db.QueryRowContext(
		s.baseCtx,
		`SELECT id, tenant_id, agent_id, user_id, name, enabled, schedule_kind, cron_expression, run_at, timezone,
		 interval_ms, payload, delete_after_run, stateless, deliver, deliver_channel, deliver_to, wake_heartbeat,
		 next_run_at, last_run_at, last_status, last_error,
		 created_at, updated_at, provider_id, model,
		 max_run_duration_seconds, max_daily_runs, consecutive_errors, precheck_config, precheck_cursor
		 FROM cron_jobs
		 WHERE id = $1 AND enabled = true AND next_run_at IS NULL`,
		id,
	)
	job, err := scanCronSingleRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		slog.Warn("cron: failed to reload claimed job", "id", id, "error", err)
		return nil, false
	}
	return job, true
}
