package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/composio"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type memComposioStore struct {
	settings map[uuid.UUID]*store.ComposioSettings
	accounts map[string]*store.ComposioAccount
}

func newMemComposioStore() *memComposioStore {
	return &memComposioStore{
		settings: map[uuid.UUID]*store.ComposioSettings{},
		accounts: map[string]*store.ComposioAccount{},
	}
}

func (m *memComposioStore) GetSettings(ctx context.Context) (*store.ComposioSettings, error) {
	tid := store.TenantIDFromContext(ctx)
	if s, ok := m.settings[tid]; ok {
		cp := *s
		cp.HasAPIKey = cp.APIKeyEncrypted != ""
		return &cp, nil
	}
	return &store.ComposioSettings{TenantID: tid, EnabledToolkits: []string{}, AuthConfigs: map[string]string{}}, nil
}

func (m *memComposioStore) UpsertSettings(ctx context.Context, s *store.ComposioSettings) error {
	tid := store.TenantIDFromContext(ctx)
	cp := *s
	cp.TenantID = tid
	if cp.APIKeyEncrypted == "" {
		if prev, ok := m.settings[tid]; ok {
			cp.APIKeyEncrypted = prev.APIKeyEncrypted
		}
	}
	m.settings[tid] = &cp
	return nil
}

func (m *memComposioStore) ListAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	tid := store.TenantIDFromContext(ctx)
	var out []store.ComposioAccount
	for _, a := range m.accounts {
		if a.TenantID == tid && a.UserID == userID {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (m *memComposioStore) ListSharedAccounts(ctx context.Context) ([]store.ComposioAccount, error) {
	tid := store.TenantIDFromContext(ctx)
	var out []store.ComposioAccount
	for _, a := range m.accounts {
		if a.TenantID == tid && strings.HasPrefix(a.UserID, "shared:") {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (m *memComposioStore) UpsertAccount(ctx context.Context, acc *store.ComposioAccount) error {
	tid := store.TenantIDFromContext(ctx)
	cp := *acc
	cp.TenantID = tid
	cp.ID = uuid.New()
	m.accounts[tid.String()+"|"+acc.UserID+"|"+acc.Toolkit] = &cp
	return nil
}

func (m *memComposioStore) MarkAccountConnected(ctx context.Context, userID, toolkit, accountRef string) error {
	tid := store.TenantIDFromContext(ctx)
	if a, ok := m.accounts[tid.String()+"|"+userID+"|"+toolkit]; ok {
		a.Status = "connected"
		if accountRef != "" {
			a.ComposioAccountRef = accountRef
		}
	}
	return nil
}

func (m *memComposioStore) DeleteAccount(ctx context.Context, userID, toolkit string) error {
	tid := store.TenantIDFromContext(ctx)
	delete(m.accounts, tid.String()+"|"+userID+"|"+toolkit)
	return nil
}

func TestComposioHandler_NeverLeaksAPIKeyAndConnectFlow(t *testing.T) {
	compSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"connected_account_id": "ca_99",
			"redirect_url":         "https://login.composio.dev/link/xyz",
		})
	}))
	defer compSrv.Close()

	st := newMemComposioStore()
	svc := composio.NewService(st, composio.NewClient(compSrv.URL, compSrv.Client()), "0123456789abcdef0123456789abcdef")
	h := NewComposioHandler(svc, nil)

	ctx := store.WithTenantID(store.WithUserID(store.WithRole(context.Background(), "admin"), "alice"), store.MasterTenantID)

	putReq := httptest.NewRequest(http.MethodPut, "/v1/composio/settings", bytes.NewBufferString(`{"apiKey":"ck_super_secret","enabled":true,"enabledToolkits":["gmail"],"authConfigs":{"gmail":"ac_1"}}`)).WithContext(ctx)
	putRec := httptest.NewRecorder()
	h.handlePutSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), "ck_super_secret") {
		t.Fatal("PUT settings response leaked raw API key")
	}

	getReq := httptest.NewRequest(http.MethodGet, "/v1/composio/settings", nil).WithContext(ctx)
	getRec := httptest.NewRecorder()
	h.handleGetSettings(getRec, getReq)
	if strings.Contains(getRec.Body.String(), "ck_super_secret") {
		t.Fatal("GET settings response leaked raw API key")
	}

	connReq := httptest.NewRequest(http.MethodPost, "/v1/composio/connect", bytes.NewBufferString(`{"toolkit":"gmail"}`)).WithContext(ctx)
	connRec := httptest.NewRecorder()
	h.handleConnect(connRec, connReq)
	if connRec.Code != http.StatusOK || !strings.Contains(connRec.Body.String(), "login.composio.dev") {
		t.Fatalf("POST connect = %d: %s", connRec.Code, connRec.Body.String())
	}
}
