// Package composio integrates Composio (https://docs.composio.dev) via its v3.1 REST API
// and streamable HTTP MCP tool router.
package composio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const DefaultBaseURL = "https://backend.composio.dev"

// Client calls the Composio v3.1 REST API using a tenant's project API key (x-api-key).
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
	UserID   string   `json:"user_id"`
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

func (c *Client) doJSON(ctx context.Context, method, path, apiKey string, body any, dst any) error {
	if strings.TrimSpace(apiKey) == "" {
		return fmt.Errorf("composio api key is required")
	}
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
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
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
