package store

import (
	"context"
	"time"
)

// RunEffectStore is the durable ledger behind runguard: which outward tools a logical run
// (e.g. "webhook:<call id>") already started. All methods are scoped to the tenant in ctx.
type RunEffectStore interface {
	// Record appends one outward tool start for logicalID. Call BEFORE executing the tool.
	Record(ctx context.Context, logicalID, toolName string) error
	// Tools returns the outward tools recorded for logicalID (empty = none).
	Tools(ctx context.Context, logicalID string) ([]string, error)
	// PurgeAllOlderThan is the cross-tenant retention sweep (background job only).
	PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
	// PurgeOlderThan deletes entries older than cutoff for the tenant in ctx.
	PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}
