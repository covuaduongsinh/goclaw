package agent

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

func TestRecallPlacementUser_ConfigAndProvider(t *testing.T) {
	user := &config.MemoryConfig{RecallPlacement: "user"}
	cases := []struct {
		name string
		cfg  *config.MemoryConfig
		prov providers.Provider
		want bool
	}{
		{"default unset", &config.MemoryConfig{}, nil, false},
		{"nil config", nil, nil, false},
		{"unknown value", &config.MemoryConfig{RecallPlacement: "bogus"}, nil, false},
		{"user on regular provider", user, nil, true},
		{"user mixed case", &config.MemoryConfig{RecallPlacement: " User "}, nil, true},
		{"user ignored for claude cli", user, &providers.ClaudeCLIProvider{}, false},
		{"user ignored for acp", user, &providers.ACPProvider{}, false},
	}
	for _, c := range cases {
		l := &Loop{memoryCfg: c.cfg, provider: c.prov}
		if got := l.recallPlacementUser(&RunRequest{}); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestStripMemoryContextBlock(t *testing.T) {
	in := "<memory_context>\n## Memory Context\nAnh Nam giao việc báo cáo\n</memory_context>\n\nchào bạn"
	if got := stripMemoryContextBlock(in); got != "chào bạn" {
		t.Fatalf("got %q", got)
	}
	for _, s := range []string{"plain", "<memory_context>unterminated", "x <memory_context>a</memory_context>"} {
		if got := stripMemoryContextBlock(s); got != s {
			t.Fatalf("%q must be untouched, got %q", s, got)
		}
	}
	req := providers.ChatRequest{
		Tools:    []providers.ToolDefinition{{Function: &providers.ToolFunctionSchema{Name: "mcp_bx24__search"}}},
		Messages: []providers.Message{{Role: "user", Content: in}},
	}
	if shouldRetryTaskMCP(req) {
		t.Fatal("memory text mentioning 'việc' must not trigger the task retry")
	}
}
