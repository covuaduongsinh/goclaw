//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// approvalTimeLayout is fixed-width so timestamps compare correctly as text.
const approvalTimeLayout = "2006-01-02T15:04:05.000000000Z"

func approvalTime(t time.Time) string { return t.UTC().Format(approvalTimeLayout) }

// SQLiteApprovalStore implements store.ApprovalStore.
type SQLiteApprovalStore struct{ db *sql.DB }

func NewSQLiteApprovalStore(db *sql.DB) *SQLiteApprovalStore { return &SQLiteApprovalStore{db: db} }

const approvalCols = `id, tenant_id, agent_id, session_key, run_id, channel, chat_id, peer_kind, tool_name,
	effect_class, args_hash, payload_redacted, requested_by, level, unattended, status, decided_by, decided_at, consumed_at,
	expires_at, created_at`

func parseApprovalTime(s string) time.Time {
	t, _ := time.Parse(approvalTimeLayout, s)
	return t
}

func scanApproval(sc interface{ Scan(...any) error }) (*store.ApprovalRequest, error) {
	var r store.ApprovalRequest
	var id, tid, aid, expires, created string
	var decided, consumed sql.NullString
	var unattended int
	if err := sc.Scan(&id, &tid, &aid, &r.SessionKey, &r.RunID, &r.Channel, &r.ChatID, &r.PeerKind, &r.ToolName,
		&r.EffectClass, &r.ArgsHash, &r.PayloadRedacted, &r.RequestedBy, &r.Level, &unattended, &r.Status, &r.DecidedBy, &decided,
		&consumed, &expires, &created); err != nil {
		return nil, err
	}
	r.Unattended = unattended != 0
	r.ID, _ = uuid.Parse(id)
	r.TenantID, _ = uuid.Parse(tid)
	r.AgentID, _ = uuid.Parse(aid)
	r.ExpiresAt, r.CreatedAt = parseApprovalTime(expires), parseApprovalTime(created)
	if decided.Valid {
		t := parseApprovalTime(decided.String)
		r.DecidedAt = &t
	}
	if consumed.Valid {
		t := parseApprovalTime(consumed.String)
		r.ConsumedAt = &t
	}
	return &r, nil
}

func (s *SQLiteApprovalStore) Create(ctx context.Context, r *store.ApprovalRequest) error {
	if r.ID == uuid.Nil {
		r.ID = uuid.Must(uuid.NewV7())
	}
	r.TenantID = tenantIDForInsert(ctx)
	if r.PayloadRedacted == "" {
		r.PayloadRedacted = "{}"
	}
	if r.Status == "" {
		r.Status = store.ApprovalStatusPending
	}
	if r.Level == "" {
		r.Level = "full"
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO approval_requests
		(id, tenant_id, agent_id, session_key, run_id, channel, chat_id, peer_kind, tool_name, effect_class,
		 args_hash, payload_redacted, requested_by, level, unattended, status, expires_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID.String(), r.TenantID.String(), r.AgentID.String(), r.SessionKey, r.RunID, r.Channel, r.ChatID,
		r.PeerKind, r.ToolName, r.EffectClass, r.ArgsHash, r.PayloadRedacted, r.RequestedBy, r.Level, boolInt(r.Unattended), r.Status,
		approvalTime(r.ExpiresAt), approvalTime(r.CreatedAt))
	return err
}

func (s *SQLiteApprovalStore) Get(ctx context.Context, id uuid.UUID) (*store.ApprovalRequest, error) {
	return scanApproval(s.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval_requests WHERE id = ? AND tenant_id = ?`,
		id.String(), store.TenantIDFromContext(ctx).String()))
}

func (s *SQLiteApprovalStore) List(ctx context.Context, f store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + approvalCols + ` FROM approval_requests WHERE tenant_id = ?`
	args := []any{store.TenantIDFromContext(ctx).String()}
	if f.Status != "" {
		q += ` AND status = ?`
		args = append(args, f.Status)
	}
	if f.AgentID != uuid.Nil {
		q += ` AND agent_id = ?`
		args = append(args, f.AgentID.String())
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ApprovalRequest
	for rows.Next() {
		r, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteApprovalStore) FindPending(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (*store.ApprovalRequest, error) {
	r, err := scanApproval(s.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval_requests
		 WHERE tenant_id = ? AND agent_id = ? AND session_key = ? AND tool_name = ? AND args_hash = ?
		   AND status = 'pending' AND expires_at > ?
		 ORDER BY created_at DESC LIMIT 1`,
		store.TenantIDFromContext(ctx).String(), agentID.String(), sessionKey, toolName, argsHash, approvalTime(now)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (s *SQLiteApprovalStore) Decide(ctx context.Context, id uuid.UUID, status, decidedBy string, now, grantUntil time.Time) (*store.ApprovalRequest, error) {
	expiry := `expires_at`
	args := []any{status, decidedBy, approvalTime(now)}
	if status == store.ApprovalStatusApproved {
		expiry = `?`
		args = append(args, approvalTime(grantUntil))
	}
	args = append(args, id.String(), store.TenantIDFromContext(ctx).String(), approvalTime(now))
	r, err := scanApproval(s.db.QueryRowContext(ctx,
		`UPDATE approval_requests SET status = ?, decided_by = ?, decided_at = ?, expires_at = `+expiry+`
		 WHERE id = ? AND tenant_id = ? AND status = 'pending' AND expires_at > ?
		 RETURNING `+approvalCols, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrApprovalNotPending
	}
	return r, err
}

func (s *SQLiteApprovalStore) ConsumeGrant(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (bool, error) {
	n := approvalTime(now)
	res, err := s.db.ExecContext(ctx,
		`UPDATE approval_requests SET consumed_at = ?
		 WHERE id = (SELECT id FROM approval_requests
		   WHERE tenant_id = ? AND agent_id = ? AND session_key = ? AND tool_name = ? AND args_hash = ?
		     AND status = 'approved' AND consumed_at IS NULL AND expires_at > ?
		   ORDER BY decided_at LIMIT 1)
		 AND consumed_at IS NULL`,
		n, store.TenantIDFromContext(ctx).String(), agentID.String(), sessionKey, toolName, argsHash, n)
	if err != nil {
		return false, err
	}
	c, _ := res.RowsAffected()
	return c == 1, nil
}

func (s *SQLiteApprovalStore) ExpireDue(ctx context.Context, now time.Time) ([]store.ApprovalRequest, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE approval_requests SET status = 'expired' WHERE status = 'pending' AND expires_at <= ?
		 RETURNING `+approvalCols, approvalTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ApprovalRequest
	for rows.Next() {
		r, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteApprovalStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM approval_requests WHERE tenant_id = ? AND status <> 'pending' AND created_at < ?`,
		store.TenantIDFromContext(ctx).String(), approvalTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *SQLiteApprovalStore) PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM approval_requests WHERE status <> 'pending' AND created_at < ?`, approvalTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
