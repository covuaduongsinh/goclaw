package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ComposioSettings stores per-tenant Composio configuration.
// APIKeyEncrypted is never exposed in HTTP/WS responses (use HasAPIKey instead).
type ComposioSettings struct {
	TenantID        uuid.UUID         `json:"tenantId"`
	APIKeyEncrypted string            `json:"-"`
	HasAPIKey       bool              `json:"hasApiKey"`
	Enabled         bool              `json:"enabled"`
	EnabledToolkits []string          `json:"enabledToolkits"`
	AuthConfigs     map[string]string `json:"authConfigs"` // toolkit -> auth_config_id
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// ComposioAccount links a GoClaw user (or "shared:<name>") to a Composio connected account.
type ComposioAccount struct {
	ID                 uuid.UUID `json:"id"`
	TenantID           uuid.UUID `json:"tenantId"`
	UserID             string    `json:"userId"`
	Toolkit            string    `json:"toolkit"`
	ComposioAccountRef string    `json:"composioAccountRef,omitempty"`
	Status             string    `json:"status"` // pending | connected | revoked
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// ComposioStore manages tenant Composio settings and connected accounts.
type ComposioStore interface {
	GetSettings(ctx context.Context) (*ComposioSettings, error)
	UpsertSettings(ctx context.Context, s *ComposioSettings) error
	ListAccounts(ctx context.Context, userID string) ([]ComposioAccount, error)
	ListSharedAccounts(ctx context.Context) ([]ComposioAccount, error)
	UpsertAccount(ctx context.Context, acc *ComposioAccount) error
	MarkAccountConnected(ctx context.Context, userID, toolkit, accountRef string) error
	DeleteAccount(ctx context.Context, userID, toolkit string) error
}
