//go:build sqlite && !sqliteonly

package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
	"github.com/nextlevelbuilder/goclaw/internal/store/sqlitestore"
)

// openMemoryScrubStores opens the full store set for whichever backend GOCLAW_STORAGE_BACKEND
// selects, bypassing the gateway.
func openMemoryScrubStores(_ context.Context) (*store.Stores, func(), error) {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	if cfg.Database.StorageBackend != "sqlite" {
		if cfg.Database.PostgresDSN == "" {
			return nil, nil, fmt.Errorf("GOCLAW_POSTGRES_DSN environment variable is not set")
		}
		stores, err := pg.NewPGStores(store.StoreConfig{
			PostgresDSN:   cfg.Database.PostgresDSN,
			EncryptionKey: os.Getenv("GOCLAW_ENCRYPTION_KEY"),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("open pg stores: %w", err)
		}
		return stores, func() { stores.DB.Close() }, nil
	}

	dataDir := cfg.ResolvedDataDir()
	sqlitePath := cfg.Database.SQLitePath
	if sqlitePath == "" {
		sqlitePath = filepath.Join(dataDir, "goclaw.db")
	}
	stores, err := sqlitestore.NewSQLiteStores(store.StoreConfig{
		SQLitePath:       sqlitePath,
		StorageBackend:   "sqlite",
		EncryptionKey:    os.Getenv("GOCLAW_ENCRYPTION_KEY"),
		SkillsStorageDir: filepath.Join(dataDir, "skills-store"),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("open sqlite stores: %w", err)
	}
	return stores, func() { stores.DB.Close() }, nil
}
