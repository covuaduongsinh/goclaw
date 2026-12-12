//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type SQLiteComposioStore struct {
	db      *sql.DB
	writeMu sync.Mutex
}

func NewSQLiteComposioStore(db *sql.DB) *SQLiteComposioStore {
	return &SQLiteComposioStore{db: db}
}

func tenantForComposio(ctx context.Context) (uuid.UUID, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return uuid.Nil, fmt.Errorf("tenant_id required")
	}
	return tid, nil
}

func (s *SQLiteComposioStore) GetSettings(ctx context.Context) (*store.ComposioSettings, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	var out store.ComposioSettings
	out.TenantID = tid
	var enabledInt int
	var toolkitsJSON, authJSON, updatedStr string
	err = s.db.QueryRowContext(ctx,
		`SELECT api_key_encrypted, enabled, enabled_toolkits, auth_configs, updated_at
		 FROM composio_settings WHERE tenant_id = ?`, tid.String(),
	).Scan(&out.APIKeyEncrypted, &enabledInt, &toolkitsJSON, &authJSON, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		out.EnabledToolkits = []string{}
		out.AuthConfigs = map[string]string{}
		return &out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Enabled = enabledInt != 0
	out.HasAPIKey = out.APIKeyEncrypted != ""
	out.UpdatedAt = parseFlexTime(updatedStr)
	_ = json.Unmarshal([]byte(toolkitsJSON), &out.EnabledToolkits)
	_ = json.Unmarshal([]byte(authJSON), &out.AuthConfigs)
	if out.EnabledToolkits == nil {
		out.EnabledToolkits = []string{}
	}
	if out.AuthConfigs == nil {
		out.AuthConfigs = map[string]string{}
	}
	return &out, nil
}

func (s *SQLiteComposioStore) UpsertSettings(ctx context.Context, cfg *store.ComposioSettings) error {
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
	enabledInt := 0
	if cfg.Enabled {
		enabledInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO composio_settings (tenant_id, api_key_encrypted, enabled, enabled_toolkits, auth_configs, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (tenant_id) DO UPDATE SET
		   api_key_encrypted = CASE WHEN excluded.api_key_encrypted != '' THEN excluded.api_key_encrypted ELSE composio_settings.api_key_encrypted END,
		   enabled = excluded.enabled,
		   enabled_toolkits = excluded.enabled_toolkits,
		   auth_configs = excluded.auth_configs,
		   updated_at = excluded.updated_at`,
		tid.String(), cfg.APIKeyEncrypted, enabledInt, string(toolkitsJSON), string(authJSON), now,
	)
	return err
}

func (s *SQLiteComposioStore) ListAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at
		 FROM composio_accounts WHERE tenant_id = ? AND user_id = ? ORDER BY toolkit ASC`,
		tid.String(), userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSQLiteComposioAccounts(rows)
}

func (s *SQLiteComposioStore) ListSharedAccounts(ctx context.Context) ([]store.ComposioAccount, error) {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at
		 FROM composio_accounts WHERE tenant_id = ? AND user_id LIKE 'shared:%' ORDER BY user_id ASC, toolkit ASC`,
		tid.String(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSQLiteComposioAccounts(rows)
}

func scanSQLiteComposioAccounts(rows *sql.Rows) ([]store.ComposioAccount, error) {
	var out []store.ComposioAccount
	for rows.Next() {
		var a store.ComposioAccount
		var idStr, tidStr, createdStr, updatedStr string
		if err := rows.Scan(&idStr, &tidStr, &a.UserID, &a.Toolkit, &a.ComposioAccountRef, &a.Status, &createdStr, &updatedStr); err != nil {
			return nil, err
		}
		a.ID, _ = uuid.Parse(idStr)
		a.TenantID, _ = uuid.Parse(tidStr)
		a.CreatedAt = parseFlexTime(createdStr)
		a.UpdatedAt = parseFlexTime(updatedStr)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *SQLiteComposioStore) UpsertAccount(ctx context.Context, acc *store.ComposioAccount) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	if acc.ID == uuid.Nil {
		acc.ID = uuid.Must(uuid.NewV7())
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO composio_accounts (id, tenant_id, user_id, toolkit, composio_account_ref, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (tenant_id, user_id, toolkit) DO UPDATE SET
		   composio_account_ref = excluded.composio_account_ref,
		   status = excluded.status,
		   updated_at = excluded.updated_at`,
		acc.ID.String(), tid.String(), acc.UserID, acc.Toolkit, acc.ComposioAccountRef, acc.Status, now, now,
	)
	return err
}

func (s *SQLiteComposioStore) MarkAccountConnected(ctx context.Context, userID, toolkit, accountRef string) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`UPDATE composio_accounts SET status = 'connected', composio_account_ref = CASE WHEN ? != '' THEN ? ELSE composio_account_ref END, updated_at = ?
		 WHERE tenant_id = ? AND user_id = ? AND toolkit = ?`,
		accountRef, accountRef, time.Now().UTC().Format(time.RFC3339Nano), tid.String(), userID, toolkit,
	)
	return err
}

func (s *SQLiteComposioStore) DeleteAccount(ctx context.Context, userID, toolkit string) error {
	tid, err := tenantForComposio(ctx)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM composio_accounts WHERE tenant_id = ? AND user_id = ? AND toolkit = ?`,
		tid.String(), userID, toolkit,
	)
	return err
}
