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

// Service manages Composio settings, encrypted tenant API keys, per-user/shared
// connected accounts, and one-time OAuth connect links.
type Service struct {
	store  store.ComposioStore
	client *Client
	encKey string

	mu     sync.Mutex
	states map[string]pendingOAuthState
}

func NewService(st store.ComposioStore, client *Client, encKey string) *Service {
	if client == nil {
		client = NewClient("", nil)
	}
	return &Service{
		store:  st,
		client: client,
		encKey: encKey,
		states: map[string]pendingOAuthState{},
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
	return s.store.UpsertSettings(ctx, &store.ComposioSettings{
		APIKeyEncrypted: enc,
		Enabled:         enabled,
		EnabledToolkits: toolkits,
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

// CreateConnectLink generates a one-time OAuth link for userID + toolkit (15m TTL).
func (s *Service) CreateConnectLink(ctx context.Context, userID, toolkit, callbackBaseURL string) (string, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(toolkit) == "" {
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
	authCfgID := cfg.AuthConfigs[toolkit]
	if authCfgID == "" {
		authCfgID = cfg.AuthConfigs[strings.ToLower(toolkit)]
	}
	if authCfgID == "" {
		return "", fmt.Errorf("no auth_config_id configured for toolkit %q", toolkit)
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
	res, err := s.client.CreateConnectLink(ctx, apiKey, ConnectLinkRequest{
		AuthConfigID: authCfgID,
		UserID:       userID,
		CallbackURL:  cbURL,
	})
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

func (s *Service) ListAccounts(ctx context.Context, userID string) ([]store.ComposioAccount, error) {
	return s.store.ListAccounts(ctx, userID)
}

func (s *Service) ListSharedAccounts(ctx context.Context) ([]store.ComposioAccount, error) {
	return s.store.ListSharedAccounts(ctx)
}

func (s *Service) DeleteAccount(ctx context.Context, userID, toolkit string) error {
	return s.store.DeleteAccount(ctx, userID, toolkit)
}
