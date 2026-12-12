package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/memory"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Compile-time check: the PG memory store can journal its writes atomically.
var _ store.JournaledMemoryWriter = (*PGMemoryStore)(nil)

// lockDocContent reads the current content of a document inside tx, locking the row. A missing
// document returns (nil, nil).
func lockDocContent(ctx context.Context, tx *sql.Tx, aid uuid.UUID, userID, path string, tenantID uuid.UUID) (*string, error) {
	var cur string
	err := tx.QueryRowContext(ctx,
		`SELECT content FROM memory_documents
		 WHERE agent_id = $1 AND COALESCE(user_id,'') = $2 AND path = $3 AND tenant_id = $4 FOR UPDATE`,
		aid, userID, path, tenantID).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cur, nil
}

// lockDocKey serialises writers of one logical document for the rest of the transaction. Row
// locks cannot protect a document that does not exist yet, so two concurrent first writes would
// both journal as "create" with no before-content.
func lockDocKey(ctx context.Context, tx *sql.Tx, aid uuid.UUID, userID, path string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, aid.String()+"|"+userID+"|"+path)
	return err
}

// PutDocumentJournaled upserts the document and appends its revision in one transaction.
func (s *PGMemoryStore) PutDocumentJournaled(ctx context.Context, agentID, userID, path, content string, meta store.MemoryWriteMeta) error {
	aid, err := parseUUID(agentID)
	if err != nil {
		return fmt.Errorf("memory put document: %w", err)
	}
	tid := tenantIDForInsert(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if err = lockDocKey(ctx, tx, aid, userID, path); err != nil {
		return err
	}
	before, err := lockDocContent(ctx, tx, aid, userID, path, tid)
	if err != nil {
		return err
	}

	var uid *string
	if userID != "" {
		uid = &userID
	}
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO memory_documents (id, agent_id, user_id, path, content, hash, tenant_id, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (agent_id, COALESCE(user_id, ''), path)
		 DO UPDATE SET content = EXCLUDED.content, hash = EXCLUDED.hash, tenant_id = EXCLUDED.tenant_id, updated_at = EXCLUDED.updated_at`,
		uuid.Must(uuid.NewV7()), aid, uid, path, content, memory.ContentHash(content), tid, time.Now()); err != nil {
		return err
	}

	if rev := store.NewMemoryRevision(tid, aid, userID, path, before, &content, meta); rev != nil {
		if _, err = tx.ExecContext(ctx, memRevInsert, revInsertArgs(rev)...); err != nil {
			return fmt.Errorf("memory revision: %w", err)
		}
	}
	return tx.Commit()
}

// DeleteDocumentJournaled deletes the document and appends its revision in one transaction.
func (s *PGMemoryStore) DeleteDocumentJournaled(ctx context.Context, agentID, userID, path string, meta store.MemoryWriteMeta) error {
	aid, err := parseUUID(agentID)
	if err != nil {
		return fmt.Errorf("memory delete document: %w", err)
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

	if err = lockDocKey(ctx, tx, aid, userID, path); err != nil {
		return err
	}
	before, err := lockDocContent(ctx, tx, aid, userID, path, tid)
	if err != nil {
		return err
	}
	if before == nil {
		return fmt.Errorf("document not found: %s", path)
	}
	if _, err = tx.ExecContext(ctx,
		`DELETE FROM memory_documents WHERE agent_id = $1 AND COALESCE(user_id,'') = $2 AND path = $3 AND tenant_id = $4`,
		aid, userID, path, tid); err != nil {
		return err
	}
	if rev := store.NewMemoryRevision(tid, aid, userID, path, before, nil, meta); rev != nil {
		if _, err = tx.ExecContext(ctx, memRevInsert, revInsertArgs(rev)...); err != nil {
			return fmt.Errorf("memory revision: %w", err)
		}
	}
	return tx.Commit()
}
