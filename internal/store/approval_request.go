package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Approval request statuses.
const (
	ApprovalStatusPending  = "pending"
	ApprovalStatusApproved = "approved"
	ApprovalStatusDenied   = "denied"
	ApprovalStatusExpired  = "expired"
)

// ErrApprovalNotPending is returned by Decide when the request is gone, already decided, or expired
// (the compare-and-set found nothing to change).
var ErrApprovalNotPending = errors.New("approval request is not pending")

// ApprovalRequest is a persisted request to run one tool call that the agent's approval level
// does not allow without a human decision. Raw tool arguments are never stored: PayloadRedacted
// is display-only and ArgsHash binds an approval to one exact call.
type ApprovalRequest struct {
	ID              uuid.UUID  `json:"id" db:"id"`
	TenantID        uuid.UUID  `json:"tenant_id" db:"tenant_id"`
	AgentID         uuid.UUID  `json:"agent_id" db:"agent_id"`
	SessionKey      string     `json:"session_key" db:"session_key"`
	RunID           string     `json:"run_id,omitempty" db:"run_id"`
	Channel         string     `json:"channel,omitempty" db:"channel"`
	ChatID          string     `json:"chat_id,omitempty" db:"chat_id"`
	PeerKind        string     `json:"peer_kind,omitempty" db:"peer_kind"`
	ToolName        string     `json:"tool_name" db:"tool_name"`
	EffectClass     string     `json:"effect_class" db:"effect_class"`
	ArgsHash        string     `json:"args_hash" db:"args_hash"`
	PayloadRedacted string     `json:"payload_redacted" db:"payload_redacted"` // JSON text
	RequestedBy     string     `json:"requested_by,omitempty" db:"requested_by"`
	Level           string     `json:"level" db:"level"`           // effective approval level of the run
	Unattended      bool       `json:"unattended" db:"unattended"` // cron/heartbeat/webhook run
	Status          string     `json:"status" db:"status"`
	DecidedBy       string     `json:"decided_by,omitempty" db:"decided_by"`
	DecidedAt       *time.Time `json:"decided_at,omitempty" db:"decided_at"`
	ConsumedAt      *time.Time `json:"consumed_at,omitempty" db:"consumed_at"`
	ExpiresAt       time.Time  `json:"expires_at" db:"expires_at"`
	CreatedAt       time.Time  `json:"created_at" db:"created_at"`
}

// ApprovalFilter selects requests for the tenant in ctx.
type ApprovalFilter struct {
	Status  string    // "" = any
	AgentID uuid.UUID // zero = any
	Limit   int       // default 50, max 200
}

// ApprovalStore persists approval requests. Every method except ExpireDue is scoped to the tenant
// in ctx (store.TenantIDFromContext).
type ApprovalStore interface {
	Create(ctx context.Context, r *ApprovalRequest) error
	Get(ctx context.Context, id uuid.UUID) (*ApprovalRequest, error)
	List(ctx context.Context, f ApprovalFilter) ([]ApprovalRequest, error)
	// FindPending returns the pending, unexpired request for the exact call, or nil.
	FindPending(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (*ApprovalRequest, error)
	// Decide atomically moves a pending, unexpired request to status (approved|denied). An
	// approval stays usable until grantUntil. Returns ErrApprovalNotPending if nothing changed.
	Decide(ctx context.Context, id uuid.UUID, status, decidedBy string, now, grantUntil time.Time) (*ApprovalRequest, error)
	// ConsumeGrant atomically uses up one approved, unconsumed, unexpired grant for the exact call.
	ConsumeGrant(ctx context.Context, agentID uuid.UUID, sessionKey, toolName, argsHash string, now time.Time) (bool, error)
	// ExpireDue marks pending requests past their deadline as expired across ALL tenants (background
	// job) and returns them so callers can notify.
	ExpireDue(ctx context.Context, now time.Time) ([]ApprovalRequest, error)
	// PurgeAllOlderThan is the cross-tenant retention sweep (background job only).
	PurgeAllOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
	// PurgeOlderThan deletes decided/expired requests older than cutoff for the tenant in ctx.
	PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}
