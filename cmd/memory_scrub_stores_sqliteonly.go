//go:build sqliteonly

package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/sqlitestore"
)

// openMemoryScrubStores opens the full SQLite store set, bypassing the gateway.
func openMemoryScrubStores(_ context.Context) (*store.Stores, func(), error) {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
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
