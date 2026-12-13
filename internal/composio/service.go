package composio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/crypto"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type pendingOAuthState struct {
	TenantID  uuid.UUID
	UserID    string
	Toolkit   string
	ExpiresAt time.Time
}

type pendingSignIn struct {
	TenantID  uuid.UUID
	Verifier  string
	URL       string
	ExpiresAt time.Time
}

type cachedCatalog struct {
	Cards     []ToolkitCard
	ExpiresAt time.Time
}

// Service manages Composio settings, encrypted tenant API keys, per-user/shared
// connected accounts, marketplace catalog cache, browser sign-in, and OAuth links.
type Service struct {
	store  store.ComposioStore
	client *Client
	encKey string

	mu      sync.Mutex
	states  map[string]pendingOAuthState
	signIns map[string]pendingSignIn
	catalog map[uuid.UUID]cachedCatalog
}

func NewService(st store.ComposioStore, client *Client, encKey string) *Service {
	if client == nil {
		client = NewClient("", nil)
	}
	return &Service{
		store:   st,
		client:  client,
		encKey:  encKey,
		states:  map[string]pendingOAuthState{},
		signIns: map[string]pendingSignIn{},
		catalog: map[uuid.UUID]cachedCatalog{},
	}
}

func (s *Service) GetSettings(ctx context.Context) (*store.ComposioSettings, error) {
	return s.store.GetSettings(ctx)
}

func (s *Service) SaveSettings(ctx context.Context, apiKey string, enabled bool, toolkits []string, authConfigs map[string]string) error {
	var enc string
	if strings.TrimSpace(apiKey) != "" {
		if s.encKey == "" {
			return fmt.Errorf("encryption key is not configured")
		}
		var err error
		enc, err = crypto.Encrypt(strings.TrimSpace(apiKey), s.encKey)
		if err != nil {
			return fmt.Errorf("encrypt api key: %w", err)
		}
	}
	normalizedToolkits := make([]string, 0, len(toolkits))
	seen := make(map[string]bool, len(toolkits))
	for _, tk := range toolkits {
		slug := strings.ToLower(strings.TrimSpace(tk))
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		normalizedToolkits = append(normalizedToolkits, slug)
	}
	return s.store.UpsertSettings(ctx, &store.ComposioSettings{
		APIKeyEncrypted: enc,
		Enabled:         enabled,
		EnabledToolkits: normalizedToolkits,
		AuthConfigs:     authConfigs,
	})
}

func (s *Service) decryptKey(cfg *store.ComposioSettings) (string, error) {
	if cfg == nil || !cfg.Enabled {
		return "", fmt.Errorf("composio is not enabled for this tenant")
	}
	if cfg.APIKeyEncrypted == "" {
		return "", fmt.Errorf("composio API key is not configured")
	}
	if s.encKey == "" {
		return "", fmt.Errorf("encryption key is not configured")
	}
	return crypto.Decrypt(cfg.APIKeyEncrypted, s.encKey)
}

func (s *Service) decryptKeyOptionalEnabled(cfg *store.ComposioSettings) (string, error) {
	if cfg == nil || cfg.APIKeyEncrypted == "" || s.encKey == "" {
		return "", fmt.Errorf("composio API key is not configured")
	}
	return crypto.Decrypt(cfg.APIKeyEncrypted, s.encKey)
}

// CreateConnectLink generates a one-time OAuth link for userID + toolkit (15m TTL).
// If no custom auth_config_id is configured for the toolkit, it automatically uses
// Composio Tool Router managed OAuth (/api/v3.1/tool_router/session/{id}/link).
func (s *Service) CreateConnectLink(ctx context.Context, userID, toolkit, callbackBaseURL string) (string, error) {
	toolkit = strings.ToLower(strings.TrimSpace(toolkit))
	if strings.TrimSpace(userID) == "" || toolkit == "" {
		return "", fmt.Errorf("user_id and toolkit are required")
	}
	cfg, err := s.store.GetSettings(ctx)
	if err != nil {
		return "", err
	}
	apiKey, err := s.decryptKey(cfg)
	if err != nil {
		return "", err
	}

	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	tid := store.TenantIDFromContext(ctx)

	s.mu.Lock()
	now := time.Now().UTC()
	for k, v := range s.states {
		if now.After(v.ExpiresAt) {
			delete(s.states, k)
		}
	}
	s.states[state] = pendingOAuthState{
		TenantID:  tid,
		UserID:    userID,
		Toolkit:   toolkit,
		ExpiresAt: now.Add(15 * time.Minute),
	}
	s.mu.Unlock()

	cbURL := strings.TrimRight(callbackBaseURL, "/") + "/v1/composio/callback?state=" + state

	authCfgID := ""
	if cfg.AuthConfigs != nil {
		authCfgID = cfg.AuthConfigs[toolkit]
	}

	var res *ConnectLinkResponse
	if authCfgID != "" {
		res, err = s.client.CreateConnectLink(ctx, apiKey, ConnectLinkRequest{
			AuthConfigID: authCfgID,
			UserID:       userID,
			CallbackURL:  cbURL,
		})
	} else {
		var sess *ToolRouterSessionResponse
		sess, err = s.client.CreateToolRouterSession(ctx, apiKey, userID, nil)
		if err == nil {
			res, err = s.client.CreateToolRouterLink(ctx, apiKey, sess.SessionID, toolkit, cbURL)
		}
	}
	if err != nil {
		s.mu.Lock()
		delete(s.states, state)
		s.mu.Unlock()
		return "", err
	}
	_ = s.store.UpsertAccount(ctx, &store.ComposioAccount{
		UserID:             userID,
		Toolkit:            toolkit,
		ComposioAccountRef: res.ConnectedAccountID,
		Status:             "pending",
	})
	return res.RedirectURL, nil
}

// HandleCallback consumes a one-time state token and marks the account connected.
func (s *Service) HandleCallback(ctx context.Context, state, accountRef string) (string, string, error) {
	s.mu.Lock()
	st, ok := s.states[state]
	if ok {
		delete(s.states, state)
	}
	s.mu.Unlock()
	if !ok || time.Now().UTC().After(st.ExpiresAt) {
		return "", "", fmt.Errorf("invalid or expired OAuth state")
	}
	tctx := store.WithTenantID(ctx, st.TenantID)
	if err := s.store.MarkAccountConnected(tctx, st.UserID, st.Toolkit, accountRef); err != nil {
		return "", "", err
	}
	return st.UserID, st.Toolkit, nil
}

// ResolveMCPURL returns a per-user Composio streamable HTTP MCP URL.
func (s *Service) ResolveMCPURL(ctx context.Context, userID string) (string, error) {
	cfg, err := s.store.GetSettings(ctx)
	if err != nil {
		return "", err
	}
	apiKey, err := s.decryptKey(cfg)
	if err != nil {
		return "", err
	}
	sess, err := s.client.CreateToolRouterSession(ctx, apiKey, userID, cfg.EnabledToolkits)
	if err != nil {
		return "", err
	}
	return sess.MCP.URL, nil
}

// GetCatalog returns marketplace toolkits (cached for 10m per tenant), filtered by optional query.
func (s *Service) GetCatalog(ctx context.Context, query string) ([]ToolkitCard, error) {
	tid := store.TenantIDFromContext(ctx)
	s.mu.Lock()
	entry, ok := s.catalog[tid]
	s.mu.Unlock()

	var cards []ToolkitCard
	if ok && time.Now().UTC().Before(entry.ExpiresAt) && len(entry.Cards) > 0 {
		cards = entry.Cards
	} else {
		apiKey := ""
		if cfg, err := s.store.GetSettings(ctx); err == nil {
			if k, kerr := s.decryptKeyOptionalEnabled(cfg); kerr == nil {
				apiKey = k
			}
		}
		var fetched []ToolkitCard
		cursor := ""
		for page := 0; page < 3; page++ {
			items, next, err := s.client.ListToolkits(ctx, apiKey, cursor, 100)
			if err != nil {
				break
			}
			fetched = append(fetched, items...)
			if next == "" {
				break
			}
			cursor = next
		}
		if len(fetched) > 0 {
			cards = fetched
			s.mu.Lock()
			s.catalog[tid] = cachedCatalog{
				Cards:     cards,
				ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
			}
			s.mu.Unlock()
		} else {
			cards = fallbackToolkits()
		}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return cards, nil
	}
	out := make([]ToolkitCard, 0, len(cards))
	for _, c := range cards {
		if strings.Contains(strings.ToLower(c.Slug), q) ||
			strings.Contains(strings.ToLower(c.Name), q) ||
			strings.Contains(strings.ToLower(c.Description), q) {
			out = append(out, c)
		}
	}
	return out, nil
}

// SyncConnectedAccounts refreshes live connection statuses from Composio API into local store.
func (s *Service) SyncConnectedAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	cfg, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	apiKey, err := s.decryptKey(cfg)
	if err != nil {
		return nil, err
	}
	remote, err := s.client.ListConnectedAccounts(ctx, apiKey, userID)
	if err != nil {
		return nil, err
	}
	for _, item := range remote {
		slug := strings.ToLower(strings.TrimSpace(item.Toolkit.Slug))
		if slug == "" {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(item.Status))
		switch status {
		case "active":
			status = "connected"
		case "initiated", "pending":
			status = "pending"
		}
		_ = s.store.UpsertAccount(ctx, &store.ComposioAccount{
			UserID:             userID,
			Toolkit:            slug,
			ComposioAccountRef: item.ID,
			Status:             status,
		})
	}
	return s.store.ListAccounts(ctx, userID)
}

// DisconnectAccount revokes the remote connected account (best-effort) and deletes local state.
func (s *Service) DisconnectAccount(ctx context.Context, userID, toolkit string) error {
	toolkit = strings.ToLower(strings.TrimSpace(toolkit))
	if cfg, err := s.store.GetSettings(ctx); err == nil {
		if apiKey, kerr := s.decryptKeyOptionalEnabled(cfg); kerr == nil {
			if accts, lerr := s.store.ListAccounts(ctx, userID); lerr == nil {
				for _, a := range accts {
					if strings.EqualFold(a.Toolkit, toolkit) && a.ComposioAccountRef != "" {
						_ = s.client.DeleteConnectedAccount(ctx, apiKey, a.ComposioAccountRef)
					}
				}
			}
		}
	}
	return s.store.DeleteAccount(ctx, userID, toolkit)
}

// ListProjectAuthConfigs discovers custom auth configs from the Composio project.
func (s *Service) ListProjectAuthConfigs(ctx context.Context) (map[string]string, error) {
	cfg, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	apiKey, err := s.decryptKeyOptionalEnabled(cfg)
	if err != nil {
		return nil, err
	}
	items, err := s.client.ListAuthConfigs(ctx, apiKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		slug := strings.ToLower(strings.TrimSpace(it.Toolkit.Slug))
		if slug != "" && it.ID != "" && strings.EqualFold(it.Status, "ENABLED") {
			if _, exists := out[slug]; !exists {
				out[slug] = it.ID
			}
		}
	}
	return out, nil
}

// StartSignIn begins a Composio browser PKCE sign-in flow.
func (s *Service) StartSignIn(ctx context.Context) (string, string, error) {
	created, err := s.client.StartCLISignIn(ctx)
	if err != nil {
		return "", "", err
	}
	tid := store.TenantIDFromContext(ctx)
	s.mu.Lock()
	now := time.Now().UTC()
	for k, v := range s.signIns {
		if now.After(v.ExpiresAt) {
			delete(s.signIns, k)
		}
	}
	s.signIns[created.ID] = pendingSignIn{
		TenantID:  tid,
		Verifier:  created.Verifier,
		URL:       created.URL,
		ExpiresAt: now.Add(10 * time.Minute),
	}
	s.mu.Unlock()
	return created.ID, created.URL, nil
}

// PollSignIn polls a pending browser PKCE sign-in and saves the linked API key for the tenant.
func (s *Service) PollSignIn(ctx context.Context, sessionID string) (string, bool, error) {
	s.mu.Lock()
	pend, ok := s.signIns[sessionID]
	s.mu.Unlock()
	if !ok || time.Now().UTC().After(pend.ExpiresAt) {
		return "expired", false, nil
	}
	polled, err := s.client.PollCLISignIn(ctx, sessionID, pend.Verifier)
	if err != nil {
		return "", false, err
	}
	if polled.Status != "linked" {
		return polled.Status, false, nil
	}
	key := strings.TrimSpace(polled.APIKey)
	if key == "" {
		return "refused", false, fmt.Errorf("composio returned empty API key")
	}
	s.mu.Lock()
	delete(s.signIns, sessionID)
	s.mu.Unlock()

	tctx := store.WithTenantID(ctx, pend.TenantID)
	cur, err := s.store.GetSettings(tctx)
	var toolkits []string
	var authCfgs map[string]string
	if err == nil && cur != nil {
		toolkits = cur.EnabledToolkits
		authCfgs = cur.AuthConfigs
	}
	if err := s.SaveSettings(tctx, key, true, toolkits, authCfgs); err != nil {
		return "", false, err
	}
	return "linked", true, nil
}

func (s *Service) ListAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	return s.store.ListAccounts(ctx, userID)
}

func (s *Service) ListSharedAccounts(ctx context.Context) ([]store.ComposioAccount, error) {
	return s.store.ListSharedAccounts(ctx)
}

func (s *Service) DeleteAccount(ctx context.Context, userID, toolkit string) error {
	return s.DisconnectAccount(ctx, userID, toolkit)
}

func fallbackToolkits() []ToolkitCard {
	return []ToolkitCard{
		{Slug: "gmail", Name: "Gmail", Description: "Read, search, draft, and send emails via Gmail", Categories: []string{"Email", "Google"}},
		{Slug: "googledrive", Name: "Google Drive", Description: "Search, read, upload, and manage Google Drive files", Categories: []string{"Storage", "Google"}},
		{Slug: "googlesheets", Name: "Google Sheets", Description: "Read and update spreadsheets in Google Sheets", Categories: []string{"Productivity", "Google"}},
		{Slug: "googlecalendar", Name: "Google Calendar", Description: "List, create, and update calendar events", Categories: []string{"Calendar", "Google"}},
		{Slug: "googledocs", Name: "Google Docs", Description: "Read and edit Google Docs documents", Categories: []string{"Documents", "Google"}},
		{Slug: "slack", Name: "Slack", Description: "Read channels and send messages in Slack", Categories: []string{"Communication"}},
		{Slug: "notion", Name: "Notion", Description: "Search, read, and create Notion pages and databases", Categories: []string{"Productivity"}},
		{Slug: "linear", Name: "Linear", Description: "Manage Linear issues, projects, and comments", Categories: []string{"Engineering"}},
		{Slug: "github", Name: "GitHub", Description: "Manage repositories, issues, and pull requests", Categories: []string{"Engineering"}},
		{Slug: "hubspot", Name: "HubSpot", Description: "Manage CRM contacts, deals, and tickets", Categories: []string{"CRM"}},
		{Slug: "discord", Name: "Discord", Description: "Read and send messages in Discord servers", Categories: []string{"Communication"}},
		{Slug: "airtable", Name: "Airtable", Description: "Query and update Airtable bases and records", Categories: []string{"Database"}},
	}
}
