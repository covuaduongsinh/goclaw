//go:build !sqlite && !sqliteonly

package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
)

// openMemoryScrubStores opens the full PG store set directly (the stores need their package-level
// sqlx handle initialised, which only the factory does), bypassing the gateway.
func openMemoryScrubStores(_ context.Context) (*store.Stores, func(), error) {
	dsn, err := resolveDSN()
	if err != nil {
		return nil, nil, err
	}
	stores, err := pg.NewPGStores(store.StoreConfig{
		PostgresDSN:   dsn,
		EncryptionKey: os.Getenv("GOCLAW_ENCRYPTION_KEY"),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("open pg stores: %w", err)
	}
	return stores, func() { stores.DB.Close() }, nil
}
