// Package composio integrates Composio (https://docs.composio.dev) via its v3.1 REST API
// and streamable HTTP MCP tool router.
package composio

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultBaseURL    = "https://backend.composio.dev"
	DefaultSignInPage = "https://dashboard.composio.dev/"
)

// Client calls the Composio v3/v3.1 REST API using a tenant's project/personal API key (x-api-key).
type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient(baseURL string, httpClient *http.Client) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), httpClient: httpClient}
}

type ToolRouterSessionRequest struct {
	UserID   string `json:"user_id"`
	Toolkits *struct {
		Enabled []string `json:"enabled,omitempty"`
	} `json:"toolkits,omitempty"`
}

type ToolRouterSessionResponse struct {
	SessionID string `json:"session_id"`
	MCP       struct {
		URL string `json:"url"`
	} `json:"mcp"`
}

// CreateToolRouterSession creates a per-user MCP session via POST /api/v3.1/tool_router/session.
func (c *Client) CreateToolRouterSession(ctx context.Context, apiKey, userID string, toolkits []string) (*ToolRouterSessionResponse, error) {
	reqBody := ToolRouterSessionRequest{UserID: userID}
	if len(toolkits) > 0 {
		reqBody.Toolkits = &struct {
			Enabled []string `json:"enabled,omitempty"`
		}{Enabled: toolkits}
	}
	var out ToolRouterSessionResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v3.1/tool_router/session", apiKey, reqBody, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateToolRouterLink creates a managed OAuth connect link directly on a Tool Router session
// via POST /api/v3.1/tool_router/session/{session_id}/link (no manual auth_config_id required).
func (c *Client) CreateToolRouterLink(ctx context.Context, apiKey, sessionID, toolkit, callbackURL string) (*ConnectLinkResponse, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(toolkit) == "" {
		return nil, fmt.Errorf("session_id and toolkit are required")
	}
	reqBody := map[string]string{
		"toolkit": toolkit,
	}
	if strings.TrimSpace(callbackURL) != "" {
		reqBody["callback_url"] = callbackURL
	}
	var out ConnectLinkResponse
	path := "/api/v3.1/tool_router/session/" + url.PathEscape(sessionID) + "/link"
	if err := c.doJSON(ctx, http.MethodPost, path, apiKey, reqBody, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type ConnectLinkRequest struct {
	AuthConfigID string `json:"auth_config_id"`
	UserID       string `json:"user_id"`
	CallbackURL  string `json:"callback_url,omitempty"`
}

type ConnectLinkResponse struct {
	ConnectedAccountID string `json:"connected_account_id"`
	RedirectURL        string `json:"redirect_url"`
}

// CreateConnectLink creates a one-time OAuth connect link via POST /api/v3/connected_accounts/link.
func (c *Client) CreateConnectLink(ctx context.Context, apiKey string, req ConnectLinkRequest) (*ConnectLinkResponse, error) {
	if strings.TrimSpace(req.AuthConfigID) == "" || strings.TrimSpace(req.UserID) == "" {
		return nil, fmt.Errorf("auth_config_id and user_id are required")
	}
	var out ConnectLinkResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v3/connected_accounts/link", apiKey, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ToolkitCard is a normalized Composio marketplace toolkit entry.
type ToolkitCard struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Logo        string   `json:"logo,omitempty"`
	Categories  []string `json:"categories,omitempty"`
	NoAuth      bool     `json:"noAuth,omitempty"`
}

type toolkitsAPIResponse struct {
	Items []struct {
		Slug   string `json:"slug"`
		Name   string `json:"name"`
		NoAuth bool   `json:"no_auth"`
		Meta   struct {
			Description string `json:"description"`
			Logo        string `json:"logo"`
			Categories  []any  `json:"categories"`
		} `json:"meta"`
	} `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// ListToolkits fetches a page of marketplace toolkits from GET /api/v3/toolkits.
func (c *Client) ListToolkits(ctx context.Context, apiKey, cursor string, limit int) ([]ToolkitCard, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	q := url.Values{}
	q.Set("limit", fmt.Sprintf("%d", limit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var resp toolkitsAPIResponse
	if err := c.doJSONOptionalAuth(ctx, http.MethodGet, "/api/v3/toolkits?"+q.Encode(), apiKey, nil, &resp); err != nil {
		return nil, "", err
	}
	cards := make([]ToolkitCard, 0, len(resp.Items))
	for _, it := range resp.Items {
		slug := strings.ToLower(strings.TrimSpace(it.Slug))
		if slug == "" {
			continue
		}
		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = slug
		}
		var cats []string
		for _, rawCat := range it.Meta.Categories {
			switch v := rawCat.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					cats = append(cats, strings.TrimSpace(v))
				}
			case map[string]any:
				if n, ok := v["name"].(string); ok && strings.TrimSpace(n) != "" {
					cats = append(cats, strings.TrimSpace(n))
				}
			}
		}
		cards = append(cards, ToolkitCard{
			Slug:        slug,
			Name:        name,
			Description: strings.TrimSpace(it.Meta.Description),
			Logo:        strings.TrimSpace(it.Meta.Logo),
			Categories:  cats,
			NoAuth:      it.NoAuth,
		})
	}
	return cards, resp.NextCursor, nil
}

type RemoteConnectedAccount struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	UserID  string `json:"user_id"`
	Toolkit struct {
		Slug string `json:"slug"`
	} `json:"toolkit"`
}

// ListConnectedAccounts lists connected accounts for a user via GET /api/v3.1/connected_accounts.
func (c *Client) ListConnectedAccounts(ctx context.Context, apiKey, userID string) ([]RemoteConnectedAccount, error) {
	q := url.Values{}
	q.Set("limit", "50")
	q.Set("order_by", "updated_at")
	q.Set("order_direction", "desc")
	if strings.TrimSpace(userID) != "" {
		q.Set("user_ids", userID)
	}
	var resp struct {
		Items []RemoteConnectedAccount `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v3.1/connected_accounts?"+q.Encode(), apiKey, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

// DeleteConnectedAccount deletes a connected account via DELETE /api/v3.1/connected_accounts/{id}.
func (c *Client) DeleteConnectedAccount(ctx context.Context, apiKey, accountID string) error {
	if strings.TrimSpace(accountID) == "" {
		return nil
	}
	return c.doJSON(ctx, http.MethodDelete, "/api/v3.1/connected_accounts/"+url.PathEscape(accountID), apiKey, nil, nil)
}

type RemoteAuthConfig struct {
	ID                    string `json:"id"`
	Status                string `json:"status"`
	IsEnabledForToolRouter bool  `json:"is_enabled_for_tool_router"`
	Toolkit               struct {
		Slug string `json:"slug"`
	} `json:"toolkit"`
}

// ListAuthConfigs fetches custom auth configs from GET /api/v3.1/auth_configs.
func (c *Client) ListAuthConfigs(ctx context.Context, apiKey string) ([]RemoteAuthConfig, error) {
	q := url.Values{}
	q.Set("is_composio_managed", "false")
	q.Set("limit", "100")
	var resp struct {
		Items []RemoteAuthConfig `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v3.1/auth_configs?"+q.Encode(), apiKey, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

type CLISignInCreated struct {
	ID        string `json:"id"`
	ExpiresAt string `json:"expiresAt"`
	Verifier  string `json:"-"`
	URL       string `json:"url"`
}

type CLISignInPolled struct {
	Status string `json:"status"`
	APIKey string `json:"api_key"`
}

// StartCLISignIn initiates a PKCE S256 Composio browser login session via POST /api/v3.1/cli/create-session.
func (c *Client) StartCLISignIn(ctx context.Context) (*CLISignInCreated, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	body := map[string]string{
		"scope":                 "user",
		"source":                "GoClaw",
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	}
	var out CLISignInCreated
	if err := c.doJSONOptionalAuth(ctx, http.MethodPost, "/api/v3.1/cli/create-session", "", body, &out); err != nil {
		return nil, err
	}
	out.Verifier = verifier
	out.URL = DefaultSignInPage + "?cliKey=" + url.QueryEscape(out.ID)
	return &out, nil
}

// PollCLISignIn checks a PKCE Composio browser login session via GET /api/v3.1/cli/get-session.
func (c *Client) PollCLISignIn(ctx context.Context, id, verifier string) (*CLISignInPolled, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v3.1/cli/get-session?id="+url.QueryEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-cli-session-secret", verifier)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("composio cli get-session: status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	var out CLISignInPolled
	if err := json.Unmarshal(respBytes, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path, apiKey string, body any, dst any) error {
	if strings.TrimSpace(apiKey) == "" {
		return fmt.Errorf("composio api key is required")
	}
	return c.doJSONOptionalAuth(ctx, method, path, apiKey, body, dst)
}

func (c *Client) doJSONOptionalAuth(ctx context.Context, method, path, apiKey string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("x-api-key", apiKey)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("composio api %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if dst != nil && len(respBytes) > 0 {
		return json.Unmarshal(respBytes, dst)
	}
	return nil
}
