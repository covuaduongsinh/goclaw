package pg

import (
	"context"
	"database/sql"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// PGRunEffectStore implements store.RunEffectStore.
type PGRunEffectStore struct{ db *sql.DB }

func NewPGRunEffectStore(db *sql.DB) *PGRunEffectStore { return &PGRunEffectStore{db: db} }

func (s *PGRunEffectStore) Record(ctx context.Context, logicalID, toolName string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_outward_effects (tenant_id, logical_id, tool_name) VALUES ($1,$2,$3)`,
		store.TenantIDFromContext(ctx), logicalID, toolName)
	return err
}

func (s *PGRunEffectStore) Tools(ctx context.Context, logicalID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tool_name FROM run_outward_effects WHERE tenant_id = $1 AND logical_id = $2 ORDER BY created_at`,
		store.TenantIDFromContext(ctx), logicalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *PGRunEffectStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM run_outward_effects WHERE tenant_id = $1 AND created_at < $2`,
		store.TenantIDFromContext(ctx), cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *PGRunEffectStore) PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM run_outward_effects WHERE created_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
