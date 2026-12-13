package composio

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/crypto"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type memComposioStore struct {
	settings *store.ComposioSettings
	accounts map[string]store.ComposioAccount
}

func (m *memComposioStore) GetSettings(_ context.Context) (*store.ComposioSettings, error) {
	if m.settings == nil {
		return &store.ComposioSettings{EnabledToolkits: []string{}, AuthConfigs: map[string]string{}}, nil
	}
	return m.settings, nil
}
func (m *memComposioStore) UpsertSettings(_ context.Context, cfg *store.ComposioSettings) error {
	if m.settings != nil && cfg.APIKeyEncrypted == "" {
		cfg.APIKeyEncrypted = m.settings.APIKeyEncrypted
	}
	cfg.HasAPIKey = cfg.APIKeyEncrypted != ""
	m.settings = cfg
	return nil
}
func (m *memComposioStore) ListAccounts(_ context.Context, userID string) ([]store.ComposioAccount, error) {
	var out []store.ComposioAccount
	for _, a := range m.accounts {
		if a.UserID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}
func (m *memComposioStore) ListSharedAccounts(_ context.Context) ([]store.ComposioAccount, error) {
	return nil, nil
}
func (m *memComposioStore) UpsertAccount(_ context.Context, a *store.ComposioAccount) error {
	if m.accounts == nil {
		m.accounts = map[string]store.ComposioAccount{}
	}
	m.accounts[a.UserID+"|"+a.Toolkit] = *a
	return nil
}
func (m *memComposioStore) MarkAccountConnected(_ context.Context, userID, toolkit, accountRef string) error {
	k := userID + "|" + toolkit
	a := m.accounts[k]
	a.UserID = userID
	a.Toolkit = toolkit
	a.Status = "connected"
	if accountRef != "" {
		a.ComposioAccountRef = accountRef
	}
	m.accounts[k] = a
	return nil
}
func (m *memComposioStore) DeleteAccount(_ context.Context, userID, toolkit string) error {
	delete(m.accounts, userID+"|"+toolkit)
	return nil
}

func TestService_ToolRouterLinkWithoutAuthConfigAndCatalogAndSignIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3.1/cli/create-session":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "cli-1", "expiresAt": "2099-01-01T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3.1/cli/get-session":
			if r.Header.Get("x-cli-session-secret") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "linked", "api_key": "uak_test_123"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/toolkits":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"slug": "googledrive", "name": "Google Drive", "meta": map[string]any{"description": "Drive files"}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3.1/tool_router/session":
			_ = json.NewEncoder(w).Encode(map[string]any{"session_id": "trs_1", "mcp": map[string]any{"url": "https://mcp.example/trs_1"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v3.1/tool_router/session/trs_1/link":
			_ = json.NewEncoder(w).Encode(map[string]any{"connected_account_id": "ca_1", "redirect_url": "https://connect.composio.dev/drive"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3.1/connected_accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "ca_1", "status": "ACTIVE", "user_id": "u1", "toolkit": map[string]any{"slug": "googledrive"}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	encKey := "0123456789abcdef0123456789abcdef"
	st := &memComposioStore{}
	svc := NewService(st, NewClient(srv.URL, srv.Client()), encKey)
	ctx := store.WithTenantID(context.Background(), uuid.New())

	// 1. Browser PKCE sign-in saves key & enables Composio.
	sid, url, err := svc.StartSignIn(ctx)
	if err != nil || !strings.Contains(url, "cliKey=cli-1") {
		t.Fatalf("StartSignIn failed: err=%v url=%s", err, url)
	}
	status, linked, err := svc.PollSignIn(ctx, sid)
	if err != nil || !linked || status != "linked" {
		t.Fatalf("PollSignIn failed: status=%s linked=%v err=%v", status, linked, err)
	}
	dec, err := crypto.Decrypt(st.settings.APIKeyEncrypted, encKey)
	if err != nil || dec != "uak_test_123" {
		t.Fatalf("expected decrypted key uak_test_123, got %q err=%v", dec, err)
	}

	// 2. Catalog fetch & search.
	cards, err := svc.GetCatalog(ctx, "drive")
	if err != nil || len(cards) != 1 || cards[0].Slug != "googledrive" {
		t.Fatalf("unexpected catalog: %+v err=%v", cards, err)
	}

	// 3. Connect without manual auth_config_id uses Tool Router /link.
	redirectURL, err := svc.CreateConnectLink(ctx, "u1", "googledrive", "https://goclaw.example")
	if err != nil || redirectURL != "https://connect.composio.dev/drive" {
		t.Fatalf("CreateConnectLink failed: url=%s err=%v", redirectURL, err)
	}

	// 4. SyncConnectedAccounts maps ACTIVE -> connected.
	accts, err := svc.SyncConnectedAccounts(ctx, "u1")
	if err != nil || len(accts) != 1 || accts[0].Status != "connected" {
		t.Fatalf("SyncConnectedAccounts failed: %+v err=%v", accts, err)
	}
}
