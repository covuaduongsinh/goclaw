//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestSQLiteComposioStore(t *testing.T) {
	db := openTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	if err := EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec(`INSERT INTO tenants (id, name, slug, status) VALUES (?, 'Master', 'master', 'active')`, store.MasterTenantID.String())

	ctx := store.WithTenantID(context.Background(), store.MasterTenantID)
	cs := NewSQLiteComposioStore(db)

	if err := cs.UpsertSettings(ctx, &store.ComposioSettings{
		APIKeyEncrypted: "enc:secret",
		Enabled:         true,
		EnabledToolkits: []string{"gmail"},
		AuthConfigs:     map[string]string{"gmail": "ac_1"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := cs.GetSettings(ctx)
	if err != nil || !got.Enabled || !got.HasAPIKey || len(got.EnabledToolkits) != 1 || got.AuthConfigs["gmail"] != "ac_1" {
		t.Fatalf("GetSettings = %+v, err=%v", got, err)
	}

	if err := cs.UpsertAccount(ctx, &store.ComposioAccount{
		UserID:  "alice",
		Toolkit: "gmail",
		Status:  "pending",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cs.MarkAccountConnected(ctx, "alice", "gmail", "ca_123"); err != nil {
		t.Fatal(err)
	}
	accs, err := cs.ListAccounts(ctx, "alice")
	if err != nil || len(accs) != 1 || accs[0].Status != "connected" || accs[0].ComposioAccountRef != "ca_123" {
		t.Fatalf("ListAccounts = %+v, err=%v", accs, err)
	}
	if err := cs.UpsertAccount(ctx, &store.ComposioAccount{
		UserID:  "shared:sales",
		Toolkit: "gmail",
		Status:  "connected",
	}); err != nil {
		t.Fatal(err)
	}
	shared, err := cs.ListSharedAccounts(ctx)
	if err != nil || len(shared) != 1 || shared[0].UserID != "shared:sales" {
		t.Fatalf("ListSharedAccounts = %+v, err=%v", shared, err)
	}
}
