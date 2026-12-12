package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// PGMemoryRevisionStore implements store.MemoryRevisionStore.
type PGMemoryRevisionStore struct{ db *sql.DB }

func NewPGMemoryRevisionStore(db *sql.DB) *PGMemoryRevisionStore {
	return &PGMemoryRevisionStore{db: db}
}

const memRevInsert = `INSERT INTO memory_revisions
	(id, tenant_id, agent_id, user_id, path, op, before_hash, after_hash, before_content, after_content,
	 actor, actor_ref, run_id, created_at)
	VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func revInsertArgs(r *store.MemoryRevision) []any {
	var before, after any
	if r.BeforeHash != "" {
		before = r.BeforeContent
	}
	if r.AfterHash != "" {
		after = r.AfterContent
	}
	return []any{r.ID, r.TenantID, r.AgentID, nullIfEmpty(r.UserID), r.Path, r.Op, r.BeforeHash, r.AfterHash,
		before, after, r.Actor, r.ActorRef, r.RunID, r.CreatedAt}
}

func (s *PGMemoryRevisionStore) Append(ctx context.Context, r *store.MemoryRevision) error {
	r.TenantID = tenantIDForInsert(ctx)
	_, err := s.db.ExecContext(ctx, memRevInsert, revInsertArgs(r)...)
	return err
}

const memRevListCols = `id, tenant_id, agent_id, COALESCE(user_id,''), path, op, before_hash, after_hash, actor, actor_ref, run_id, created_at`

func (s *PGMemoryRevisionStore) List(ctx context.Context, f store.MemoryRevisionFilter) ([]store.MemoryRevision, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + memRevListCols + ` FROM memory_revisions WHERE tenant_id = $1 AND agent_id = $2`
	args := []any{store.TenantIDFromContext(ctx), f.AgentID}
	if f.Path != "" {
		args = append(args, f.Path)
		q += fmt.Sprintf(" AND path = $%d", len(args))
	}
	if f.OnlyUser {
		args = append(args, f.UserID)
		q += fmt.Sprintf(" AND COALESCE(user_id,'') = $%d", len(args))
	}
	if !f.Before.IsZero() {
		args = append(args, f.Before)
		q += fmt.Sprintf(" AND created_at < $%d", len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.MemoryRevision
	for rows.Next() {
		var r store.MemoryRevision
		if err := rows.Scan(&r.ID, &r.TenantID, &r.AgentID, &r.UserID, &r.Path, &r.Op, &r.BeforeHash, &r.AfterHash,
			&r.Actor, &r.ActorRef, &r.RunID, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGMemoryRevisionStore) Get(ctx context.Context, id uuid.UUID) (*store.MemoryRevision, error) {
	var r store.MemoryRevision
	var before, after sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT `+memRevListCols+`, before_content, after_content
		FROM memory_revisions WHERE id = $1 AND tenant_id = $2`, id, store.TenantIDFromContext(ctx)).
		Scan(&r.ID, &r.TenantID, &r.AgentID, &r.UserID, &r.Path, &r.Op, &r.BeforeHash, &r.AfterHash,
			&r.Actor, &r.ActorRef, &r.RunID, &r.CreatedAt, &before, &after)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	r.BeforeContent, r.AfterContent = before.String, after.String
	return &r, nil
}

func (s *PGMemoryRevisionStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_revisions WHERE tenant_id = $1 AND created_at < $2`,
		store.TenantIDFromContext(ctx), cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
