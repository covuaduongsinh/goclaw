package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type PGComposioStore struct {
	db *sql.DB
}

func NewPGComposioStore(db *sql.DB) *PGComposioStore {
	return &PGComposioStore{db: db}
}

func tenantForComposio(ctx context.Context) (uuid.UUID, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return uuid.Nil, fmt.Errorf("tenant_id required")
	}
	return tid, nil
}

func (s *PGComposioStore) GetSettings(ctx context.Context) (*store.ComposioSettings, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	var out store.ComposioSettings
	out.TenantID = tid
	var toolkitsJSON, authJSON []byte
	err = s.db.QueryRowContext(ctx,
		`SELECT api_key_encrypted, enabled, enabled_toolkits, auth_configs, updated_at
		 FROM composio_settings WHERE tenant_id = $1`, tid,
	).Scan(&out.APIKeyEncrypted, &out.Enabled, &toolkitsJSON, &authJSON, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		out.EnabledToolkits = []string{}
		out.AuthConfigs = map[string]string{}
		return &out, nil
	}
	if err != nil {
		return nil, err
	}
	out.HasAPIKey = out.APIKeyEncrypted != ""
	_ = json.Unmarshal(toolkitsJSON, &out.EnabledToolkits)
	_ = json.Unmarshal(authJSON, &out.AuthConfigs)
	if out.EnabledToolkits == nil {
		out.EnabledToolkits = []string{}
	}
	if out.AuthConfigs == nil {
		out.AuthConfigs = map[string]string{}
	}
	return &out, nil
}

func (s *PGComposioStore) UpsertSettings(ctx context.Context, cfg *store.ComposioSettings) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	toolkitsJSON, _ := json.Marshal(cfg.EnabledToolkits)
	if cfg.EnabledToolkits == nil {
		toolkitsJSON = []byte("[]")
	}
	authJSON, _ := json.Marshal(cfg.AuthConfigs)
	if cfg.AuthConfigs == nil {
		authJSON = []byte("{}")
	}
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO composio_settings (tenant_id, api_key_encrypted, enabled, enabled_toolkits, auth_configs, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (tenant_id) DO UPDATE SET
		   api_key_encrypted = CASE WHEN EXCLUDED.api_key_encrypted != '' THEN EXCLUDED.api_key_encrypted ELSE composio_settings.api_key_encrypted END,
		   enabled = EXCLUDED.enabled,
		   enabled_toolkits = EXCLUDED.enabled_toolkits,
		   auth_configs = EXCLUDED.auth_configs,
		   updated_at = EXCLUDED.updated_at`,
		tid, cfg.APIKeyEncrypted, cfg.Enabled, toolkitsJSON, authJSON, now,
	)
	return err
}

func (s *PGComposioStore) ListAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at
		 FROM composio_accounts WHERE tenant_id = $1 AND user_id = $2 ORDER BY toolkit ASC`,
		tid, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPGComposioAccounts(rows)
}

func (s *PGComposioStore) ListSharedAccounts(ctx context.Context) ([]store.ComposioAccount, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at
		 FROM composio_accounts WHERE tenant_id = $1 AND user_id LIKE 'shared:%' ORDER BY user_id ASC, toolkit ASC`,
		tid,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPGComposioAccounts(rows)
}

func scanPGComposioAccounts(rows *sql.Rows) ([]store.ComposioAccount, error) {
	var out []store.ComposioAccount
	for rows.Next() {
		var a store.ComposioAccount
		if err := rows.Scan(&a.ID, &a.TenantID, &a.UserID, &a.Toolkit, &a.ComposioAccountRef, &a.Status, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PGComposioStore) UpsertAccount(ctx context.Context, acc *store.ComposioAccount) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	if acc.ID == uuid.Nil {
		acc.ID = uuid.Must(uuid.NewV7())
	}
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO composio_accounts (id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (tenant_id, user_id, toolkit) DO UPDATE SET
		   composio_account_ref = EXCLUDED.composio_account_ref,
		   status = EXCLUDED.status,
		   updated_at = EXCLUDED.updated_at`,
		acc.ID, tid, acc.UserID, acc.Toolkit, acc.ComposioAccountRef, acc.Status, now, now,
	)
	return err
}

func (s *PGComposioStore) MarkAccountConnected(ctx context.Context, userID, toolkit, accountRef string) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE composio_accounts SET status = 'connected', composio_account_ref = CASE WHEN $1 != '' THEN $1 ELSE composio_account_ref END, updated_at = $2
		 WHERE tenant_id = $3 AND user_id = $4 AND toolkit = $5`,
		accountRef, time.Now().UTC(), tid, userID, toolkit,
	)
	return err
}

func (s *PGComposioStore) DeleteAccount(ctx context.Context, userID, toolkit string) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM composio_accounts WHERE tenant_id = $1 AND user_id = $2 AND toolkit = $3`,
		tid, userID, toolkit,
	)
	return err
}
