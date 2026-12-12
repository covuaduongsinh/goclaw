package composio

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

func TestClientSessionAndConnectLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "ck_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v3.1/tool_router/session":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sess_1",
				"mcp":        map[string]any{"url": "https://connect.composio.dev/mcp/sess_1"},
			})
		case "/api/v3/connected_accounts/link":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connected_account_id": "ca_1",
				"redirect_url":         "https://login.composio.dev/link/abc",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	sess, err := c.CreateToolRouterSession(context.Background(), "ck_test", "u1", []string{"gmail"})
	if err != nil || sess.MCP.URL != "https://connect.composio.dev/mcp/sess_1" {
		t.Fatalf("CreateToolRouterSession = %+v, err=%v", sess, err)
	}
	link, err := c.CreateConnectLink(context.Background(), "ck_test", ConnectLinkRequest{
		AuthConfigID: "ac_gmail",
		UserID:       "u1",
		CallbackURL:  "https://gw.example.com/v1/composio/callback",
	})
	if err != nil || link.RedirectURL != "https://login.composio.dev/link/abc" {
		t.Fatalf("CreateConnectLink = %+v, err=%v", link, err)
	}
}

func TestMatchSelector(t *testing.T) {
	allow := []string{"mcp:composio:gmail_*", "mcp:composio:googlesheets_get_*"}
	deny := []string{"mcp:composio:gmail_send_*"}

	if !MatchSelector(allow, deny, "gmail_list_messages") {
		t.Fatal("expected gmail_list_messages to be allowed")
	}
	if !MatchSelector(allow, deny, "mcp_composio__gmail_list_messages") {
		t.Fatal("expected BridgeTool-prefixed mcp_composio__gmail_list_messages to be allowed")
	}
	if MatchSelector(allow, deny, "gmail_send_email") {
		t.Fatal("expected exclude to win over allow")
	}
	if MatchSelector(allow, deny, "slack_post_message") {
		t.Fatal("expected unmatched tool to be denied")
	}
	if MatchSelector([]string{"mcp:composio:nonexistent"}, nil, "gmail_list_messages") {
		t.Fatal("non-existent selector must select nothing, never fall back to all")
	}
}

func TestClassifyAction(t *testing.T) {
	if got := ClassifyAction("GMAIL_FETCH_EMAILS", nil); got != tools.EffectRead {
		t.Fatalf("GMAIL_FETCH_EMAILS = %s, want read", got)
	}
	if got := ClassifyAction("GMAIL_SEND_EMAIL", nil); got != tools.EffectOutward {
		t.Fatalf("GMAIL_SEND_EMAIL = %s, want outward", got)
	}
	if got := ClassifyAction("CUSTOM_ACTION", []string{"custom_action"}); got != tools.EffectRead {
		t.Fatalf("explicit read-only = %s, want read", got)
	}
}
