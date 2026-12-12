package pg

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// PGApprovalStore implements store.ApprovalStore.
type PGApprovalStore struct{ db *sql.DB }

func NewPGApprovalStore(db *sql.DB) *PGApprovalStore { return &PGApprovalStore{db: db} }

const approvalCols = `id, tenant_id, agent_id, session_key, run_id, channel, chat_id, peer_kind, tool_name,
	effect_class, args_hash, payload_redacted::text, requested_by, level, unattended, status, decided_by, decided_at, consumed_at,
	expires_at, created_at`

func scanApproval(sc interface{ Scan(...any) error }) (*store.ApprovalRequest, error) {
	var r store.ApprovalRequest
	var decided, consumed sql.NullTime
	if err := sc.Scan(&r.ID, &r.TenantID, &r.AgentID, &r.SessionKey, &r.RunID, &r.Channel, &r.ChatID, &r.PeerKind,
		&r.ToolName, &r.EffectClass, &r.ArgsHash, &r.PayloadRedacted, &r.RequestedBy, &r.Level, &r.Unattended, &r.Status, &r.DecidedBy,
		&decided, &consumed, &r.ExpiresAt, &r.CreatedAt); err != nil {
		return nil, err
	}
	if decided.Valid {
		r.DecidedAt = &decided.Time
	}
	if consumed.Valid {
		r.ConsumedAt = &consumed.Time
	}
	return &r, nil
}

func (s *PGApprovalStore) Create(ctx context.Context, r *store.ApprovalRequest) error {
	if r.ID == uuid.Nil {
		r.ID = uuid.Must(uuid.NewV7())
	}
	r.TenantID = store.TenantIDFromContext(ctx)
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
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,$14,$15,$16,$17,$18)`,
		r.ID, r.TenantID, r.AgentID, r.SessionKey, r.RunID, r.Channel, r.ChatID, r.PeerKind, r.ToolName,
		r.EffectClass, r.ArgsHash, r.PayloadRedacted, r.RequestedBy, r.Level, r.Unattended, r.Status, r.ExpiresAt, r.CreatedAt)
	return err
}

func (s *PGApprovalStore) Get(ctx context.Context, id uuid.UUID) (*store.ApprovalRequest, error) {
	return scanApproval(s.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval_requests WHERE id = $1 AND tenant_id = $2`,
		id, store.TenantIDFromContext(ctx)))
}

func (s *PGApprovalStore) List(ctx context.Context, f store.ApprovalFilter) ([]store.ApprovalRequest, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + approvalCols + ` FROM approval_requests WHERE tenant_id = $1`
	args := []any{store.TenantIDFromContext(ctx)}
	if f.Status != "" {
		args = append(args, f.Status)
		q += ` AND status = $` + itoa(len(args))
	}
	if f.AgentID != uuid.Nil {
		args = append(args, f.AgentID)
		q += ` AND agent_id = $` + itoa(len(args))
	}
	args = append(args, limit)
	q += ` ORDER BY created_at DESC, id DESC LIMIT $` + itoa(len(args))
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

func (s *PGApprovalStore) FindPending(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (*store.ApprovalRequest, error) {
	r, err := scanApproval(s.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval_requests
		 WHERE tenant_id = $1 AND agent_id = $2 AND session_key = $3 AND tool_name = $4 AND args_hash = $5
		   AND status = 'pending' AND expires_at > $6
		 ORDER BY created_at DESC LIMIT 1`,
		store.TenantIDFromContext(ctx), agentID, sessionKey, toolName, argsHash, now))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (s *PGApprovalStore) Decide(ctx context.Context, id uuid.UUID, status, decidedBy string, now, grantUntil time.Time) (*store.ApprovalRequest, error) {
	newExpiry := "expires_at"
	args := []any{status, decidedBy, now, id, store.TenantIDFromContext(ctx)}
	if status == store.ApprovalStatusApproved {
		newExpiry = "$6"
		args = append(args, grantUntil)
	}
	r, err := scanApproval(s.db.QueryRowContext(ctx,
		`UPDATE approval_requests SET status = $1, decided_by = $2, decided_at = $3, expires_at = `+newExpiry+`
		 WHERE id = $4 AND tenant_id = $5 AND status = 'pending' AND expires_at > $3
		 RETURNING `+approvalCols, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrApprovalNotPending
	}
	return r, err
}

func (s *PGApprovalStore) ConsumeGrant(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE approval_requests SET consumed_at = $1
		 WHERE id = (SELECT id FROM approval_requests
		   WHERE tenant_id = $2 AND agent_id = $3 AND session_key = $4 AND tool_name = $5 AND args_hash = $6
		     AND status = 'approved' AND consumed_at IS NULL AND expires_at > $1
		   ORDER BY decided_at LIMIT 1 FOR UPDATE SKIP LOCKED)`,
		now, store.TenantIDFromContext(ctx), agentID, sessionKey, toolName, argsHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *PGApprovalStore) ExpireDue(ctx context.Context, now time.Time) ([]store.ApprovalRequest, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE approval_requests SET status = 'expired' WHERE status = 'pending' AND expires_at <= $1
		 RETURNING `+approvalCols, now)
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

func (s *PGApprovalStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM approval_requests WHERE tenant_id = $1 AND status <> 'pending' AND created_at < $2`,
		store.TenantIDFromContext(ctx), cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *PGApprovalStore) PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM approval_requests WHERE status <> 'pending' AND created_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
