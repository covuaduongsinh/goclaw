package memoryguard

import (
	"context"
	"log/slog"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DefaultRevisionRetentionDays is how long memory journal entries are kept when unconfigured.
const DefaultRevisionRetentionDays = 90

// PurgeRevisions deletes journal entries older than days for every tenant. days == 0 uses the
// default; days < 0 disables purging. Returns the number of rows removed.
func PurgeRevisions(ctx context.Context, revs store.MemoryRevisionStore, tenants store.TenantStore, days int, now time.Time) int64 {
	if days < 0 || revs == nil || tenants == nil {
		return 0
	}
	if days == 0 {
		days = DefaultRevisionRetentionDays
	}
	list, err := tenants.ListTenants(ctx)
	if err != nil {
		slog.Warn("memory.revision_purge: list tenants failed", "error", err)
		return 0
	}
	cutoff := now.AddDate(0, 0, -days)
	var total int64
	for _, t := range list {
		n, err := revs.PurgeOlderThan(store.WithTenantID(ctx, t.ID), cutoff)
		if err != nil {
			slog.Warn("memory.revision_purge failed", "tenant", t.ID, "error", err)
			continue
		}
		total += n
	}
	if total > 0 {
		slog.Info("memory.revision_purge completed", "deleted", total, "retention_days", days)
	}
	return total
}

// StartRevisionRetention purges expired journal entries every interval until the returned
// stop function is called. daysFn is read on each run so config changes apply without restart.
func StartRevisionRetention(revs store.MemoryRevisionStore, tenants store.TenantStore, daysFn func() int, interval time.Duration) func() {
	stop := make(chan struct{})
	go func() {
		PurgeRevisions(context.Background(), revs, tenants, daysFn(), time.Now()) // once at startup: restarts must not postpone purging
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				PurgeRevisions(context.Background(), revs, tenants, daysFn(), time.Now())
			case <-stop:
				return
			}
		}
	}()
	return func() { close(stop) }
}
