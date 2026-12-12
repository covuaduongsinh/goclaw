package pg

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func (s *PGCronStore) claimOccurrence(ctx context.Context, tenantID, jobID uuid.UUID, scheduledFor time.Time) (bool, error) {
	if tenantID == uuid.Nil {
		tenantID = store.MasterTenantID
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO cron_occurrences (id, tenant_id, job_id, scheduled_for, status, started_at)
		 VALUES ($1, $2, $3, $4, 'running', $5)
		 ON CONFLICT (job_id, scheduled_for) DO NOTHING`,
		uuid.Must(uuid.NewV7()), tenantID, jobID, scheduledFor.UTC(), time.Now().UTC(),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *PGCronStore) completeOccurrence(ctx context.Context, jobID uuid.UUID, scheduledFor time.Time, status, reason string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE cron_occurrences SET status = $1, reason = $2, finished_at = $3
		 WHERE job_id = $4 AND scheduled_for = $5`,
		status, reason, time.Now().UTC(), jobID, scheduledFor.UTC(),
	)
	return err
}

func (s *PGCronStore) recordMissedOccurrence(ctx context.Context, tenantID, jobID uuid.UUID, scheduledFor time.Time, missedCount int) error {
	if missedCount <= 0 {
		return nil
	}
	if tenantID == uuid.Nil {
		tenantID = store.MasterTenantID
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cron_occurrences (id, tenant_id, job_id, scheduled_for, status, missed_count, reason, finished_at)
		 VALUES ($1, $2, $3, $4, 'missed', $5, 'server_downtime', $6)
		 ON CONFLICT (job_id, scheduled_for) DO NOTHING`,
		uuid.Must(uuid.NewV7()), tenantID, jobID, scheduledFor.UTC(), missedCount, time.Now().UTC(),
	)
	return err
}

func (s *PGCronStore) countRecentAIRuns(ctx context.Context, jobID uuid.UUID, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM cron_occurrences
		 WHERE job_id = $1 AND status IN ('running', 'ran', 'failed') AND COALESCE(reason, '') != 'quiet' AND created_at >= $2`,
		jobID, since.UTC(),
	).Scan(&count)
	return count, err
}

func (s *PGCronStore) updatePrecheckCursor(ctx context.Context, jobID uuid.UUID, cursor string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE cron_jobs SET precheck_cursor = $1, updated_at = $2 WHERE id = $3`,
		cursor, time.Now().UTC(), jobID,
	)
	return err
}

// ListOccurrences returns durable occurrence records for a job (or all tenant jobs if jobID=="").
func (s *PGCronStore) ListOccurrences(ctx context.Context, jobID string, limit, offset int) ([]store.CronOccurrence, int, error) {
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
		args = append(args, tid)
		where = fmt.Sprintf(" WHERE tenant_id = $%d", len(args))
	} else {
		where = " WHERE 1=1"
	}
	if jobID != "" {
		jid, err := uuid.Parse(jobID)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid job id: %w", err)
		}
		args = append(args, jid)
		where += fmt.Sprintf(" AND job_id = $%d", len(args))
	}

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM cron_occurrences"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := fmt.Sprintf(
		`SELECT id, tenant_id, job_id, scheduled_for, status, missed_count, reason, started_at, finished_at, created_at
		 FROM cron_occurrences%s ORDER BY scheduled_for DESC LIMIT $%d OFFSET $%d`,
		where, len(args)+1, len(args)+2,
	)
	rows, err := s.db.QueryContext(ctx, q, append(args, limit, offset)...)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()

	var out []store.CronOccurrence
	for rows.Next() {
		var occ store.CronOccurrence
		var id, jid uuid.UUID
		var startedAt, finishedAt sql.NullTime
		if err := rows.Scan(&id, &occ.TenantID, &jid, &occ.ScheduledFor, &occ.Status, &occ.MissedCount, &occ.Reason, &startedAt, &finishedAt, &occ.CreatedAt); err != nil {
			continue
		}
		occ.ID = id.String()
		occ.JobID = jid.String()
		if startedAt.Valid {
			occ.StartedAt = &startedAt.Time
		}
		if finishedAt.Valid {
			occ.FinishedAt = &finishedAt.Time
		}
		out = append(out, occ)
	}
	return out, total, rows.Err()
}
