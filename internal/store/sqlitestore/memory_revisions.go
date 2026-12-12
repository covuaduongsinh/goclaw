//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// memRevTimeLayout is fixed-width so created_at compares correctly as text.
const memRevTimeLayout = "2006-01-02T15:04:05.000000000Z"

func memRevTime(t time.Time) string { return t.UTC().Format(memRevTimeLayout) }

// SQLiteMemoryRevisionStore implements store.MemoryRevisionStore.
type SQLiteMemoryRevisionStore struct{ db *sql.DB }

func NewSQLiteMemoryRevisionStore(db *sql.DB) *SQLiteMemoryRevisionStore {
	return &SQLiteMemoryRevisionStore{db: db}
}

const memRevInsert = `INSERT INTO memory_revisions
	(id, tenant_id, agent_id, user_id, path, op, before_hash, after_hash, before_content, after_content,
	 actor, actor_ref, run_id, created_at)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

func memRevArgs(r *store.MemoryRevision) []any {
	var uid, before, after any
	if r.UserID != "" {
		uid = r.UserID
	}
	if r.BeforeHash != "" {
		before = r.BeforeContent
	}
	if r.AfterHash != "" {
		after = r.AfterContent
	}
	return []any{r.ID.String(), r.TenantID.String(), r.AgentID.String(), uid, r.Path, r.Op, r.BeforeHash, r.AfterHash,
		before, after, r.Actor, r.ActorRef, r.RunID, memRevTime(r.CreatedAt)}
}

func (s *SQLiteMemoryRevisionStore) Append(ctx context.Context, r *store.MemoryRevision) error {
	r.TenantID = tenantIDForInsert(ctx)
	_, err := s.db.ExecContext(ctx, memRevInsert, memRevArgs(r)...)
	return err
}

const memRevListCols = `id, tenant_id, agent_id, COALESCE(user_id,''), path, op, before_hash, after_hash, actor, actor_ref, run_id, created_at`

func scanMemRev(sc interface{ Scan(...any) error }, extra ...any) (*store.MemoryRevision, error) {
	var r store.MemoryRevision
	var id, tid, aid, created string
	dest := append([]any{&id, &tid, &aid, &r.UserID, &r.Path, &r.Op, &r.BeforeHash, &r.AfterHash,
		&r.Actor, &r.ActorRef, &r.RunID, &created}, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	r.ID, _ = uuid.Parse(id)
	r.TenantID, _ = uuid.Parse(tid)
	r.AgentID, _ = uuid.Parse(aid)
	r.CreatedAt, _ = time.Parse(memRevTimeLayout, created)
	return &r, nil
}

func (s *SQLiteMemoryRevisionStore) List(ctx context.Context, f store.MemoryRevisionFilter) ([]store.MemoryRevision, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + memRevListCols + ` FROM memory_revisions WHERE tenant_id = ? AND agent_id = ?`
	args := []any{store.TenantIDFromContext(ctx).String(), f.AgentID.String()}
	if f.Path != "" {
		q += " AND path = ?"
		args = append(args, f.Path)
	}
	if f.OnlyUser {
		q += " AND COALESCE(user_id,'') = ?"
		args = append(args, f.UserID)
	}
	if !f.Before.IsZero() {
		q += " AND created_at < ?"
		args = append(args, memRevTime(f.Before))
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.MemoryRevision
	for rows.Next() {
		r, err := scanMemRev(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteMemoryRevisionStore) Get(ctx context.Context, id uuid.UUID) (*store.MemoryRevision, error) {
	var before, after sql.NullString
	r, err := scanMemRev(s.db.QueryRowContext(ctx, `SELECT `+memRevListCols+`, before_content, after_content
		FROM memory_revisions WHERE id = ? AND tenant_id = ?`, id.String(), store.TenantIDFromContext(ctx).String()),
		&before, &after)
	if err != nil {
		return nil, err
	}
	r.BeforeContent, r.AfterContent = before.String, after.String
	return r, nil
}

func (s *SQLiteMemoryRevisionStore) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_revisions WHERE tenant_id = ? AND created_at < ?`,
		store.TenantIDFromContext(ctx).String(), memRevTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- atomic journaled writes on the memory store ---

var _ store.JournaledMemoryWriter = (*SQLiteMemoryStore)(nil)

func readDocInTx(ctx context.Context, tx *sql.Tx, agentID, userID, path, tenantID string) (*string, error) {
	var cur string
	err := tx.QueryRowContext(ctx,
		`SELECT content FROM memory_documents
		 WHERE agent_id = ? AND COALESCE(user_id,'') = ? AND path = ? AND tenant_id = ?`,
		agentID, userID, path, tenantID).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cur, nil
}

func (s *SQLiteMemoryStore) PutDocumentJournaled(ctx context.Context, agentID, userID, path, content string, meta store.MemoryWriteMeta) error {
	aid, err := uuid.Parse(agentID)
	if err != nil {
		return fmt.Errorf("memory put document: invalid agent id: %w", err)
	}
	tid := tenantIDForInsert(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	before, err := readDocInTx(ctx, tx, agentID, userID, path, tid.String())
	if err != nil {
		return err
	}
	var uid *string
	if userID != "" {
		uid = &userID
	}
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO memory_documents (id, agent_id, user_id, path, content, hash, tenant_id, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (agent_id, COALESCE(user_id, ''), path)
		 DO UPDATE SET content = excluded.content, hash = excluded.hash,
		               tenant_id = excluded.tenant_id, updated_at = excluded.updated_at`,
		uuid.Must(uuid.NewV7()).String(), agentID, uid, path, content, store.MemoryContentHash(content), tid.String(), time.Now().UTC()); err != nil {
		return err
	}
	if rev := store.NewMemoryRevision(tid, aid, userID, path, before, &content, meta); rev != nil {
		if _, err = tx.ExecContext(ctx, memRevInsert, memRevArgs(rev)...); err != nil {
			return fmt.Errorf("memory revision: %w", err)
		}
	}
	return tx.Commit()
}

func (s *SQLiteMemoryStore) DeleteDocumentJournaled(ctx context.Context, agentID, userID, path string, meta store.MemoryWriteMeta) error {
	aid, err := uuid.Parse(agentID)
	if err != nil {
		return fmt.Errorf("memory delete document: invalid agent id: %w", err)
	}
	tid, err := requireTenantID(ctx) // deletes fail closed without a tenant, like DeleteDocument
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	before, err := readDocInTx(ctx, tx, agentID, userID, path, tid.String())
	if err != nil {
		return err
	}
	if before == nil {
		return fmt.Errorf("document not found: %s", path)
	}
	if _, err = tx.ExecContext(ctx,
		`DELETE FROM memory_documents WHERE agent_id = ? AND COALESCE(user_id,'') = ? AND path = ? AND tenant_id = ?`,
		agentID, userID, path, tid.String()); err != nil {
		return err
	}
	if rev := store.NewMemoryRevision(tid, aid, userID, path, before, nil, meta); rev != nil {
		if _, err = tx.ExecContext(ctx, memRevInsert, memRevArgs(rev)...); err != nil {
			return fmt.Errorf("memory revision: %w", err)
		}
	}
	return tx.Commit()
}
