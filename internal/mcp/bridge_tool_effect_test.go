package mcp

import (
	"encoding/json"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

func TestBridgeToolEffectClass(t *testing.T) {
	hints := ParseToolHints(json.RawMessage(`{"tool_hints":{"read_only_tools":["get_data"]}}`))
	mk := func(name string) *BridgeTool {
		return NewBridgeTool("svc", mcpgo.Tool{Name: name}, nil, "", 0, nil, [16]byte{}, nil).WithReadOnly(hints.IsReadOnly(name))
	}
	if got := tools.ClassifyTool(mk("get_data")); got != tools.EffectRead {
		t.Fatalf("admin read-only tool = %q", got)
	}
	if got := tools.ClassifyTool(mk("put_data")); got != tools.EffectOutward {
		t.Fatalf("default MCP tool must be outward, got %q", got)
	}
}
