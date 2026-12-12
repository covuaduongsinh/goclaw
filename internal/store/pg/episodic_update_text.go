package pg

import (
	"context"
	"fmt"

	"github.com/lib/pq"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// UpdateText rewrites an episodic summary's text in place (used by `goclaw memory scrub`).
// The stored embedding is cleared so the embedding backfill regenerates it from the new text
// instead of keeping a vector derived from the old, secret-bearing one.
// Implements memoryguard.EpisodicTextUpdater (kept out of store.EpisodicStore on purpose).
func (s *PGEpisodicStore) UpdateText(ctx context.Context, id, summary, l0 string, topics []string) error {
	tenantID := store.TenantIDFromContext(ctx)
	res, err := s.db.ExecContext(ctx, `
		UPDATE episodic_summaries
		SET summary = $1, l0_abstract = $2, key_topics = $3, embedding = NULL
		WHERE id = $4 AND tenant_id = $5`,
		summary, l0, pq.Array(topics), id, tenantID)
	if err != nil {
		return fmt.Errorf("episodic update text: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("episodic update text: summary %s not found", id)
	}
	return nil
}
