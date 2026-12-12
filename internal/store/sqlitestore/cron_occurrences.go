//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func (s *SQLiteCronStore) claimOccurrence(ctx context.Context, tenantID, jobID uuid.UUID, scheduledFor time.Time) (bool, error) {
	if tenantID == uuid.Nil {
		tenantID = store.MasterTenantID
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO cron_occurrences (id, tenant_id, job_id, scheduled_for, status, started_at)
		 VALUES (?, ?, ?, ?, 'running', ?)
		 ON CONFLICT (job_id, scheduled_for) DO NOTHING`,
		uuid.Must(uuid.NewV7()).String(), tenantID.String(), jobID.String(),
		scheduledFor.UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLiteCronStore) completeOccurrence(ctx context.Context, jobID uuid.UUID, scheduledFor time.Time, status, reason string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx,
		`UPDATE cron_occurrences SET status = ?, reason = ?, finished_at = ?
		 WHERE job_id = ? AND scheduled_for = ?`,
		status, reason, time.Now().UTC().Format(time.RFC3339Nano),
		jobID.String(), scheduledFor.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *SQLiteCronStore) recordMissedOccurrence(ctx context.Context, tenantID, jobID uuid.UUID, scheduledFor time.Time, missedCount int) error {
	if missedCount <= 0 {
		return nil
	}
	if tenantID == uuid.Nil {
		tenantID = store.MasterTenantID
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cron_occurrences (id, tenant_id, job_id, scheduled_for, status, missed_count, reason, finished_at)
		 VALUES (?, ?, ?, ?, 'missed', ?, 'server_downtime', ?)
		 ON CONFLICT (job_id, scheduled_for) DO NOTHING`,
		uuid.Must(uuid.NewV7()).String(), tenantID.String(), jobID.String(),
		scheduledFor.UTC().Format(time.RFC3339Nano), missedCount, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *SQLiteCronStore) countRecentAIRuns(ctx context.Context, jobID uuid.UUID, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM cron_occurrences
		 WHERE job_id = ? AND status IN ('running', 'ran', 'failed') AND COALESCE(reason, '') != 'quiet' AND created_at >= ?`,
		jobID.String(), since.UTC().Format(time.RFC3339Nano),
	).Scan(&count)
	return count, err
}

func (s *SQLiteCronStore) updatePrecheckCursor(ctx context.Context, jobID uuid.UUID, cursor string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx,
		`UPDATE cron_jobs SET precheck_cursor = ?, updated_at = ? WHERE id = ?`,
		cursor, time.Now().UTC(), jobID.String(),
	)
	return err
}

// ListOccurrences returns durable occurrence records for a job (or all tenant jobs if jobID=="").
func (s *SQLiteCronStore) ListOccurrences(ctx context.Context, jobID string, limit, offset int) ([]store.CronOccurrence, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var where string
	var args []any
	if !store.IsCrossTenant(ctx) {
		tid := store.TenantIDFromContext(ctx)
		if tid == uuid.Nil {
			return nil, 0, fmt.Errorf("tenant_id required")
		}
		args = append(args, tid.String())
		where = " WHERE tenant_id = ?"
	} else {
		where = " WHERE 1=1"
	}
	if jobID != "" {
		if _, err := uuid.Parse(jobID); err != nil {
			return nil, 0, fmt.Errorf("invalid job id: %w", err)
		}
		args = append(args, jobID)
		where += " AND job_id = ?"
	}

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM cron_occurrences"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := `SELECT id, tenant_id, job_id, scheduled_for, status, missed_count, reason, started_at, finished_at, created_at
		 FROM cron_occurrences` + where + ` ORDER BY scheduled_for DESC LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, q, append(args, limit, offset)...)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()

	var out []store.CronOccurrence
	for rows.Next() {
		var occ store.CronOccurrence
		var tidStr, schedStr, createdStr string
		var startedAt, finishedAt nullSqliteTime
		if err := rows.Scan(&occ.ID, &tidStr, &occ.JobID, &schedStr, &occ.Status, &occ.MissedCount, &occ.Reason, &startedAt, &finishedAt, &createdStr); err != nil {
			continue
		}
		occ.TenantID, _ = uuid.Parse(tidStr)
		occ.ScheduledFor = parseFlexTime(schedStr)
		occ.CreatedAt = parseFlexTime(createdStr)
		if startedAt.Valid {
			t := startedAt.Time
			occ.StartedAt = &t
		}
		if finishedAt.Valid {
			t := finishedAt.Time
			occ.FinishedAt = &t
		}
		out = append(out, occ)
	}
	return out, total, rows.Err()
}

func parseFlexTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
