//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

)

// SQLiteRunEffectStore implements store.RunEffectStore.
type SQLiteRunEffectStore struct{ db *sql.DB }

func NewSQLiteRunEffectStore(db *sql.DB) *SQLiteRunEffectStore { return &SQLiteRunEffectStore{db: db} }

func (s *SQLiteRunEffectStore) Record(ctx context.Context, logicalID, toolName string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO run_outward_effects (id, tenant_id, logical_id, tool_name, created_at) VALUES (?,?,?,?,?)`,
		uuid.NewString(), tenantIDForInsert(ctx).String(), logicalID, toolName, approvalTime(time.Now()))
	return err
}

func (s *SQLiteRunEffectStore) Tools(ctx context.Context, logicalID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tool_name FROM run_outward_effects WHERE tenant_id = ? AND logical_id = ? ORDER BY created_at`,
		tenantIDForInsert(ctx).String(), logicalID)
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

func (s *SQLiteRunEffectStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM run_outward_effects WHERE tenant_id = ? AND created_at < ?`,
		tenantIDForInsert(ctx).String(), approvalTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *SQLiteRunEffectStore) PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM run_outward_effects WHERE created_at < ?`, approvalTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
