// Package precheck implements deterministic, code-only cron pre-checks that run before
// invoking an LLM turn. If nothing new is found, the occurrence is skipped with zero AI cost.
// Errors are returned explicitly so callers never treat a failed check as "nothing new".
package precheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/security"
)

const (
	TypeHTTPJSON        = "http_json"
	TypeMCPReadonlyTool = "mcp_readonly_tool"
	TypeCalendarWindow  = "calendar_window"
	TypeNewMail         = "new_mail"
)

// Spec configures a pre-built deterministic check on a cron job.
type Spec struct {
	Type           string         `json:"type"`
	URL            string         `json:"url,omitempty"`
	JSONPath       string         `json:"jsonPath,omitempty"`
	MCPServer      string         `json:"mcpServer,omitempty"`
	MCPTool        string         `json:"mcpTool,omitempty"`
	MCPArgs        map[string]any `json:"mcpArgs,omitempty"`
	LookaheadHours int            `json:"lookaheadHours,omitempty"`
}

// Result describes whether new work was detected and the cursor to persist after a successful AI turn.
type Result struct {
	HasNew     bool
	NextCursor string
}

// MCPCaller invokes a read-only MCP tool on behalf of precheck.
type MCPCaller func(ctx context.Context, server, tool string, args map[string]any) (string, error)

// Run executes spec against the previous cursor.
// A non-nil error means the check failed — callers must NOT skip or advance the cursor.
func Run(ctx context.Context, spec Spec, cursor string, httpClient *http.Client, mcpCaller MCPCaller) (Result, error) {
	switch strings.TrimSpace(spec.Type) {
	case "":
		return Result{HasNew: true}, nil
	case TypeHTTPJSON:
		return runHTTPJSON(ctx, spec, cursor, httpClient)
	case TypeMCPReadonlyTool:
		return runMCPReadonly(ctx, spec, cursor, mcpCaller)
	case TypeCalendarWindow:
		hours := spec.LookaheadHours
		if hours <= 0 {
			hours = 36
		}
		now := time.Now().UTC()
		return runMCPReadonly(ctx, Spec{
			Type:     TypeMCPReadonlyTool,
			MCPServer: "composio",
			MCPTool:  "GOOGLECALENDAR_FIND_EVENT",
			MCPArgs: map[string]any{
				"timeMin": now.Format(time.RFC3339),
				"timeMax": now.Add(time.Duration(hours) * time.Hour).Format(time.RFC3339),
			},
			JSONPath: spec.JSONPath,
		}, cursor, mcpCaller)
	case TypeNewMail:
		return runMCPReadonly(ctx, Spec{
			Type:      TypeMCPReadonlyTool,
			MCPServer: "composio",
			MCPTool:   "GMAIL_FETCH_EMAILS",
			MCPArgs:   map[string]any{"max_results": 5, "query": "is:unread"},
			JSONPath:  spec.JSONPath,
		}, cursor, mcpCaller)
	default:
		return Result{}, fmt.Errorf("unknown precheck type %q", spec.Type)
	}
}

func runHTTPJSON(ctx context.Context, spec Spec, cursor string, client *http.Client) (Result, error) {
	if strings.TrimSpace(spec.URL) == "" {
		return Result{}, fmt.Errorf("http_json precheck requires url")
	}
	if client == nil {
		if _, _, err := security.Validate(spec.URL); err != nil {
			return Result{}, fmt.Errorf("http_json precheck ssrf blocked: %w", err)
		}
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return Result{}, fmt.Errorf("build precheck request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("precheck http get: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("precheck http status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, fmt.Errorf("read precheck body: %w", err)
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return Result{}, fmt.Errorf("parse precheck json: %w", err)
	}
	val, ok := extractDotPath(doc, spec.JSONPath)
	if !ok || isEmptyValue(val) {
		return Result{HasNew: false, NextCursor: cursor}, nil
	}
	token := canonicalToken(val)
	if token == "" || token == cursor {
		return Result{HasNew: false, NextCursor: cursor}, nil
	}
	return Result{HasNew: true, NextCursor: token}, nil
}

func runMCPReadonly(ctx context.Context, spec Spec, cursor string, caller MCPCaller) (Result, error) {
	if strings.TrimSpace(spec.MCPTool) == "" {
		return Result{}, fmt.Errorf("mcp_readonly_tool precheck requires mcpTool")
	}
	if caller == nil {
		return Result{}, fmt.Errorf("mcp caller not configured")
	}
	out, err := caller(ctx, spec.MCPServer, spec.MCPTool, spec.MCPArgs)
	if err != nil {
		return Result{}, err
	}
	trimmed := strings.TrimSpace(out)
	if trimmed == "" || trimmed == "[]" || trimmed == "{}" || trimmed == "null" {
		return Result{HasNew: false, NextCursor: cursor}, nil
	}
	if spec.JSONPath != "" {
		var doc any
		if err := json.Unmarshal([]byte(trimmed), &doc); err == nil {
			val, ok := extractDotPath(doc, spec.JSONPath)
			if !ok || isEmptyValue(val) {
				return Result{HasNew: false, NextCursor: cursor}, nil
			}
			trimmed = canonicalToken(val)
		}
	}
	if trimmed == "" || trimmed == cursor {
		return Result{HasNew: false, NextCursor: cursor}, nil
	}
	return Result{HasNew: true, NextCursor: trimmed}, nil
}

func extractDotPath(doc any, path string) (any, bool) {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	if p == "" {
		return doc, true
	}
	cur := doc
	for _, seg := range strings.Split(p, ".") {
		if seg == "" {
			continue
		}
		switch v := cur.(type) {
		case map[string]any:
			nxt, ok := v[seg]
			if !ok {
				return nil, false
			}
			cur = nxt
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(v) {
				return nil, false
			}
			cur = v[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	case bool:
		return !x
	case float64:
		return x == 0
	}
	return false
}

func canonicalToken(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
