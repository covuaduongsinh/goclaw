//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"fmt"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// UpdateText rewrites an episodic summary's text in place (used by `goclaw memory scrub`).
// Implements memoryguard.EpisodicTextUpdater (kept out of store.EpisodicStore on purpose).
func (s *SQLiteEpisodicStore) UpdateText(ctx context.Context, id, summary, l0 string, topics []string) error {
	tenantID := store.TenantIDFromContext(ctx)
	res, err := s.db.ExecContext(ctx, `
		UPDATE episodic_summaries
		SET summary = ?, l0_abstract = ?, key_topics = ?
		WHERE id = ? AND tenant_id = ?`,
		summary, l0, jsonStringArray(topics), id, tenantID.String())
	if err != nil {
		return fmt.Errorf("episodic update text: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("episodic update text: summary %s not found", id)
	}
	return nil
}
