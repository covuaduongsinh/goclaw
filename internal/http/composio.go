package http

import (
	"encoding/json"
	"html"
	"net/http"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/composio"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// ComposioHandler exposes tenant-scoped Composio settings, shared accounts,
// personal connected accounts, and OAuth connect/callback endpoints.
type ComposioHandler struct {
	svc     *composio.Service
	tenants store.TenantStore
}

func NewComposioHandler(svc *composio.Service, tenants store.TenantStore) *ComposioHandler {
	return &ComposioHandler{svc: svc, tenants: tenants}
}

func (h *ComposioHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/composio/settings", h.auth(h.handleGetSettings))
	mux.HandleFunc("PUT /v1/composio/settings", h.auth(h.handlePutSettings))
	mux.HandleFunc("GET /v1/composio/accounts/shared", h.auth(h.handleListShared))
	mux.HandleFunc("POST /v1/composio/accounts/shared", h.auth(h.handleCreateShared))
	mux.HandleFunc("DELETE /v1/composio/accounts/shared", h.auth(h.handleDeleteShared))
	mux.HandleFunc("GET /v1/composio/accounts", h.auth(h.handleListMine))
	mux.HandleFunc("POST /v1/composio/connect", h.auth(h.handleConnect))
	mux.HandleFunc("GET /v1/composio/callback", h.handleCallback)
}

func (h *ComposioHandler) auth(next http.HandlerFunc) http.HandlerFunc {
	return requireAuth("", next)
}

func (h *ComposioHandler) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if isTenantAdmin(r.Context(), h.tenants) {
		return true
	}
	if store.RoleFromContext(r.Context()) == string(permissions.RoleAdmin) {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "tenant admin required"})
	return false
}

func (h *ComposioHandler) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	cfg, err := h.svc.GetSettings(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *ComposioHandler) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body struct {
		APIKey          string            `json:"apiKey"`
		Enabled         bool              `json:"enabled"`
		EnabledToolkits []string          `json:"enabledToolkits"`
		AuthConfigs     map[string]string `json:"authConfigs"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := h.svc.SaveSettings(r.Context(), body.APIKey, body.Enabled, body.EnabledToolkits, body.AuthConfigs); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cfg, _ := h.svc.GetSettings(r.Context())
	writeJSON(w, http.StatusOK, cfg)
}

func (h *ComposioHandler) handleListShared(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	rows, err := h.svc.ListSharedAccounts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []store.ComposioAccount{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": rows})
}

func (h *ComposioHandler) handleCreateShared(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body struct {
		Name    string `json:"name"`
		Toolkit string `json:"toolkit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "default"
	}
	userID := "shared:" + name
	url, err := h.svc.CreateConnectLink(r.Context(), userID, body.Toolkit, requestOrigin(r))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirectUrl": url, "userId": userID})
}

func (h *ComposioHandler) handleDeleteShared(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	userID := r.URL.Query().Get("userId")
	toolkit := r.URL.Query().Get("toolkit")
	if !strings.HasPrefix(userID, "shared:") || toolkit == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "shared userId and toolkit required"})
		return
	}
	if err := h.svc.DeleteAccount(r.Context(), userID, toolkit); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *ComposioHandler) handleListMine(w http.ResponseWriter, r *http.Request) {
	uid := store.UserIDFromContext(r.Context())
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user_id required"})
		return
	}
	rows, err := h.svc.ListAccounts(r.Context(), uid)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []store.ComposioAccount{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": rows})
}

func (h *ComposioHandler) handleConnect(w http.ResponseWriter, r *http.Request) {
	uid := store.UserIDFromContext(r.Context())
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user_id required"})
		return
	}
	var body struct {
		Toolkit string `json:"toolkit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	url, err := h.svc.CreateConnectLink(r.Context(), uid, body.Toolkit, requestOrigin(r))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirectUrl": url})
}

func (h *ComposioHandler) handleCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if state == "" {
		http.Error(w, "missing state", http.StatusBadRequest)
		return
	}
	// Never trust connectedAccountId from the unauthenticated query string;
	// CreateConnectLink already persisted the API-returned account ref.
	_, toolkit, err := h.svc.HandleCallback(r.Context(), state, "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte("<html><body><h3>Connected " + html.EscapeString(toolkit) + "</h3><p>You can close this window and return to GoClaw.</p></body></html>"))
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
